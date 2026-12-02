// Package crosstenant replays an API's routes as a second tenant and as an
// anonymous caller, using objects created by the first tenant, and reports any
// route that lets them read, change or delete that data.
package crosstenant

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"time"
)

// Status is the outcome of one route called by one caller.
type Status string

const (
	Finding        Status = "FINDING"
	OK             Status = "ok"
	BaselineFailed Status = "baseline failed"
	Skipped        Status = "skipped"
)

// Result is one row of the report.
type Result struct {
	Route    string
	Caller   string // "a", "b", "anonymous", or "-" for skipped routes
	Status   Status
	Evidence string
}

// Tester replays a Config against a live API.
type Tester struct {
	BaseURL string
	TokenA  string
	TokenB  string
	// AllowWrites runs non-GET routes. They change data on the target.
	AllowWrites bool
	// NoChecks disables follow-up checks, leaving only status codes and the canary.
	NoChecks bool
}

const maxBody = 1 << 20

var client = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if req.URL.Host != via[0].URL.Host {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

// Run replays every route. A non-GET route is skipped unless AllowWrites is set.
// A route whose call as A is not 2xx is reported as a baseline failure and not
// called as anyone else.
func (t *Tester) Run(cfg *Config) ([]Result, error) {
	var out []Result
	for _, r := range cfg.Routes {
		if r.Method != http.MethodGet && !t.AllowWrites {
			out = append(out, Result{Route: r.name(), Caller: "-", Status: Skipped,
				Evidence: "write route, needs -allow-writes"})
			continue
		}
		baseline, err := t.probe(cfg, r, "a")
		if err != nil {
			return out, err
		}
		out = append(out, baseline)
		if baseline.Status == BaselineFailed {
			continue
		}
		for _, who := range []string{"b", "anonymous"} {
			res, err := t.probe(cfg, r, who)
			if err != nil {
				return out, err
			}
			out = append(out, res)
		}
	}
	return out, nil
}

// probe seeds fresh objects and calls one route as one caller. Seeding again
// for every call keeps one route's damage from hiding another's.
func (t *Tester) probe(cfg *Config, r Route, who string) (Result, error) {
	res := Result{Route: r.name(), Caller: who}
	ids, err := t.seed(cfg)
	if err != nil {
		return res, err
	}
	path := fill(r.Path, ids)
	if who == "a" {
		resp, err := t.send(r.Method, path, r.Body, t.token(who))
		if err != nil {
			return res, err
		}
		res.Status, res.Evidence = OK, fmt.Sprintf("HTTP %d", resp.status)
		if !isSuccess(resp.status) {
			res.Status = BaselineFailed
		}
		return res, nil
	}

	check := r.Check
	if t.NoChecks {
		check = nil
	}
	var before any
	if check != nil && check.Unchanged != "" {
		v, err := t.snapshot(check, ids)
		if err != nil {
			res.Status, res.Evidence = BaselineFailed, "check: "+err.Error()
			return res, nil
		}
		before = v
	}

	resp, err := t.send(r.Method, path, r.Body, t.token(who))
	if err != nil {
		return res, err
	}
	var evidence []string
	if isSuccess(resp.status) {
		evidence = append(evidence, fmt.Sprintf("HTTP %d", resp.status))
	}
	if cfg.Canary != "" && bytes.Contains(resp.body, []byte(cfg.Canary)) {
		evidence = append(evidence, "response contains canary")
	}
	if check != nil {
		ev, err := t.verify(check, ids, before)
		if err != nil {
			return res, err
		}
		evidence = append(evidence, ev...)
	}

	if len(evidence) == 0 {
		res.Status, res.Evidence = OK, fmt.Sprintf("HTTP %d", resp.status)
	} else {
		res.Status, res.Evidence = Finding, strings.Join(evidence, "; ")
	}
	return res, nil
}

// seed creates the configured objects as tenant A and returns their ids by name.
func (t *Tester) seed(cfg *Config) (map[string]string, error) {
	ids := map[string]string{}
	for _, s := range cfg.Seed {
		resp, err := t.send(s.Method, s.Path, s.Body, t.token("a"))
		if err != nil {
			return nil, fmt.Errorf("seed %q: %w", s.Name, err)
		}
		if !isSuccess(resp.status) {
			return nil, fmt.Errorf("seed %q: HTTP %d", s.Name, resp.status)
		}
		v, err := Pointer(resp.body, s.ID)
		if err != nil {
			return nil, fmt.Errorf("seed %q: %w", s.Name, err)
		}
		id, err := idString(v)
		if err != nil {
			return nil, fmt.Errorf("seed %q: %w", s.Name, err)
		}
		ids[s.Name] = id
	}
	return ids, nil
}

// verify runs the check's follow-up and returns the evidence for each condition
// that holds.
func (t *Tester) verify(c *Check, ids map[string]string, before any) ([]string, error) {
	resp, err := t.followUp(c, ids)
	if err != nil {
		return nil, err
	}
	var ev []string
	if c.Denied && isSuccess(resp.status) {
		ev = append(ev, fmt.Sprintf("follow-up GET as %s: HTTP %d, expected denied", c.tenant(), resp.status))
	}
	if c.Exists && resp.status == http.StatusNotFound {
		ev = append(ev, fmt.Sprintf("follow-up GET as %s: 404, object was deleted", c.tenant()))
	}
	if c.Unchanged != "" && isSuccess(resp.status) {
		after, err := Pointer(resp.body, c.Unchanged)
		if err != nil || !reflect.DeepEqual(before, after) {
			ev = append(ev, fmt.Sprintf("follow-up GET as %s: %s changed", c.tenant(), c.Unchanged))
		}
	}
	return ev, nil
}

// snapshot reads the value the check's Unchanged pointer names, before the call.
func (t *Tester) snapshot(c *Check, ids map[string]string) (any, error) {
	resp, err := t.followUp(c, ids)
	if err != nil {
		return nil, err
	}
	if !isSuccess(resp.status) {
		return nil, fmt.Errorf("GET as %s: HTTP %d", c.tenant(), resp.status)
	}
	return Pointer(resp.body, c.Unchanged)
}

func (t *Tester) followUp(c *Check, ids map[string]string) (response, error) {
	return t.send(c.Method, fill(c.Path, ids), nil, t.token(c.tenant()))
}

type response struct {
	status int
	body   []byte
}

func (t *Tester) send(method, path string, body json.RawMessage, token string) (response, error) {
	var rd io.Reader
	if len(body) > 0 {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, t.BaseURL+path, rd)
	if err != nil {
		return response{}, err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return response{}, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	return response{status: resp.StatusCode, body: b}, err
}

func (t *Tester) token(who string) string {
	switch who {
	case "a":
		return t.TokenA
	case "b":
		return t.TokenB
	}
	return ""
}

func isSuccess(status int) bool {
	return status >= 200 && status < 300
}

func idString(v any) (string, error) {
	var id string
	switch x := v.(type) {
	case string:
		id = x
	case json.Number:
		id = x.String()
	default:
		return "", fmt.Errorf("id is %T, want string or number", v)
	}
	if id == "" {
		return "", errors.New("id is empty")
	}
	return id, nil
}
