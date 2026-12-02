package crosstenant

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Kage7047/crosstenant/demo"
)

const demoConfig = "examples/demo.json"

// plantedBugs maps each planted bug to the route that carries it, and says
// whether a tester that only looks at status codes and the canary finds it.
// extra lists other routes that legitimately show the same leak: with
// get-no-owner-check, B can read A's note, so the share route's "denied"
// follow-up (a GET as B) succeeds too.
var plantedBugs = []struct {
	bug        string
	route      string
	extra      []string
	statusOnly bool
}{
	{"get-no-owner-check", "GET /notes/{note}", []string{"POST /notes/{note}/share"}, true},
	{"put-owner-from-body", "PUT /notes/{note}", nil, true},
	{"delete-404-but-deletes", "DELETE /notes/{note}", nil, false},
	{"list-trusts-owner-param", "GET /notes?owner=a", nil, true},
	{"export-no-auth", "GET /notes/{note}/export", nil, true},
	{"share-no-owner-check", "POST /notes/{note}/share", nil, true},
}

func bugSet(names ...string) map[string]bool {
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	return set
}

// runDemo starts the demo API with the given bugs and replays the demo config.
func runDemo(t *testing.T, bugs map[string]bool, tester Tester) []Result {
	t.Helper()
	srv := httptest.NewServer(demo.New(bugs))
	t.Cleanup(srv.Close)
	cfg, err := LoadConfig(demoConfig)
	if err != nil {
		t.Fatal(err)
	}
	tester.BaseURL = srv.URL
	tester.TokenA = "token-a"
	tester.TokenB = "token-b"
	results, err := tester.Run(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return results
}

func filter(results []Result, status Status) []Result {
	var out []Result
	for _, r := range results {
		if r.Status == status {
			out = append(out, r)
		}
	}
	return out
}

func TestFixedAPIHasNoFindings(t *testing.T) {
	results := runDemo(t, nil, Tester{AllowWrites: true})
	if f := filter(results, Finding); len(f) > 0 {
		t.Errorf("fixed API: %d findings: %+v", len(f), f)
	}
	if f := filter(results, BaselineFailed); len(f) > 0 {
		t.Errorf("fixed API: %d baseline failures: %+v", len(f), f)
	}
}

func TestEachPlantedBugIsFound(t *testing.T) {
	for _, tc := range plantedBugs {
		t.Run(tc.bug, func(t *testing.T) {
			results := runDemo(t, bugSet(tc.bug), Tester{AllowWrites: true})
			if f := filter(results, BaselineFailed); len(f) > 0 {
				t.Fatalf("baseline failures: %+v", f)
			}
			found := filter(results, Finding)
			if len(found) == 0 {
				t.Fatalf("no finding for %s", tc.bug)
			}
			for _, f := range found {
				if f.Route != tc.route && !slices.Contains(tc.extra, f.Route) {
					t.Errorf("finding on %q, want only %q: %s", f.Route, tc.route, f.Evidence)
				}
			}
			if !slices.ContainsFunc(found, func(f Result) bool { return f.Route == tc.route }) {
				t.Errorf("no finding on %q", tc.route)
			}

			blind := runDemo(t, bugSet(tc.bug), Tester{AllowWrites: true, NoChecks: true})
			if got := len(filter(blind, Finding)) > 0; got != tc.statusOnly {
				t.Errorf("status-code-only tester finds %s: %v, want %v", tc.bug, got, tc.statusOnly)
			}
		})
	}
}

// TestStatusCodeOnlyTesterMissesDelete is the control: the delete bug answers
// 404 to the other tenant, so only the follow-up check can see the deletion.
func TestStatusCodeOnlyTesterMissesDelete(t *testing.T) {
	bugs := bugSet("delete-404-but-deletes")
	blind := runDemo(t, bugs, Tester{AllowWrites: true, NoChecks: true})
	if n := len(filter(blind, Finding)); n != 0 {
		t.Fatalf("status-code-only tester reported %d findings, want 0", n)
	}
	seen := runDemo(t, bugs, Tester{AllowWrites: true})
	f := filter(seen, Finding)
	if len(f) != 1 || f[0].Route != "DELETE /notes/{note}" || f[0].Caller != "b" {
		t.Fatalf("with checks: got %+v, want one finding for DELETE as b", f)
	}
}

func TestWritesNeedAllowWrites(t *testing.T) {
	var mu sync.Mutex
	var writes []string
	api := demo.New(bugSet(demo.Bugs...))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Seeding POSTs to /notes is expected; any other write is not.
		if r.Method != http.MethodGet && !(r.Method == http.MethodPost && r.URL.Path == "/notes") {
			mu.Lock()
			writes = append(writes, r.Method+" "+r.URL.Path)
			mu.Unlock()
		}
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	cfg, err := LoadConfig(demoConfig)
	if err != nil {
		t.Fatal(err)
	}
	tester := Tester{BaseURL: srv.URL, TokenA: "token-a", TokenB: "token-b"}
	results, err := tester.Run(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(writes) != 0 {
		t.Errorf("writes sent without -allow-writes: %v", writes)
	}
	if n := len(filter(results, Skipped)); n != 3 {
		t.Errorf("skipped %d routes, want 3 (PUT, DELETE, POST share)", n)
	}

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/notes?owner=a", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer token-a")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "A's secret note") || strings.Contains(string(body), "changed by B") {
		t.Errorf("seeded note was changed: %s", body)
	}
}

func TestBaselineFailureIsNotAFinding(t *testing.T) {
	cfg, err := ParseConfig([]byte(`{
		"seed": [{"name": "note", "method": "POST", "path": "/notes", "body": {"title": "t", "text": "CANARY-A-1"}, "id": "/id"}],
		"routes": [{"method": "GET", "path": "/no-such-route/{note}"}],
		"canary": "CANARY-A"
	}`))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(demo.New(nil))
	t.Cleanup(srv.Close)
	tester := Tester{BaseURL: srv.URL, TokenA: "token-a", TokenB: "token-b"}
	results, err := tester.Run(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Status != BaselineFailed || results[0].Caller != "a" {
		t.Fatalf("got %+v, want one baseline failure as a", results)
	}
}
