package crosstenant

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// Config describes the objects to seed as tenant A and the routes to replay.
type Config struct {
	Seed   []Seed  `json:"seed"`
	Routes []Route `json:"routes"`
	// Canary is a string that must never appear in a response to another caller.
	// Empty disables the canary check.
	Canary string `json:"canary"`
}

// Seed creates an object as tenant A before the test. ID is a JSON pointer into
// the response giving the object's id; it is available to paths as {Name}.
type Seed struct {
	Name   string          `json:"name"`
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body"`
	ID     string          `json:"id"`
}

// Route is called as A (must succeed), then as B and anonymously.
type Route struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body"`
	Check  *Check          `json:"check"`
}

// Check is a follow-up request, made after a route call, that shows whether the
// effect happened anyway. As is the tenant making it ("a" by default).
//   - Unchanged: the JSON pointer value must equal its value before the call.
//   - Exists: a 404 from the follow-up means the object is gone.
//   - Denied: a 2xx from the follow-up is a finding.
type Check struct {
	Method    string `json:"method"`
	Path      string `json:"path"`
	As        string `json:"as"`
	Unchanged string `json:"unchanged"`
	Exists    bool   `json:"exists"`
	Denied    bool   `json:"denied"`
}

var placeholder = regexp.MustCompile(`\{([^{}]*)\}`)

// LoadConfig reads and validates a JSON config file.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseConfig(data)
}

// ParseConfig decodes and validates a JSON config.
func ParseConfig(data []byte) (*Config, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &cfg, nil
}

func (c *Config) validate() error {
	if len(c.Routes) == 0 {
		return errors.New("no routes")
	}
	names := map[string]bool{}
	for i, s := range c.Seed {
		if s.Name == "" || s.Method == "" || s.Path == "" || s.ID == "" {
			return fmt.Errorf("seed %d: name, method, path and id are required", i)
		}
		if names[s.Name] {
			return fmt.Errorf("seed %q: duplicate name", s.Name)
		}
		names[s.Name] = true
	}
	for i := range c.Routes {
		r := &c.Routes[i]
		r.Method = strings.ToUpper(r.Method)
		if r.Method == "" || r.Path == "" {
			return fmt.Errorf("route %d: method and path are required", i)
		}
		if err := checkPlaceholders(r.Path, names); err != nil {
			return fmt.Errorf("route %d: %w", i, err)
		}
		if ck := r.Check; ck != nil {
			ck.Method = strings.ToUpper(ck.Method)
			if ck.Method == "" || ck.Path == "" {
				return fmt.Errorf("route %d: check needs method and path", i)
			}
			if ck.As != "" && ck.As != "a" && ck.As != "b" {
				return fmt.Errorf("route %d: check as must be a or b, not %q", i, ck.As)
			}
			if !ck.Exists && !ck.Denied && ck.Unchanged == "" {
				return fmt.Errorf("route %d: check has no condition", i)
			}
			if err := checkPlaceholders(ck.Path, names); err != nil {
				return fmt.Errorf("route %d check: %w", i, err)
			}
		}
	}
	return nil
}

func checkPlaceholders(path string, names map[string]bool) error {
	for _, m := range placeholder.FindAllStringSubmatch(path, -1) {
		if !names[m[1]] {
			return fmt.Errorf("path %q: unknown placeholder {%s}", path, m[1])
		}
	}
	return nil
}

// fill replaces {name} placeholders with seeded ids.
// fill puts the seeded ids into a path. The ids come from the server under test, so they are
// escaped: an id like "../admin" or "1?x=" must not change which route is called.
func fill(path string, ids map[string]string) string {
	for name, id := range ids {
		path = strings.ReplaceAll(path, "{"+name+"}", url.PathEscape(id))
	}
	return path
}

func (c *Check) tenant() string {
	if c.As == "" {
		return "a"
	}
	return c.As
}

func (r Route) name() string {
	return r.Method + " " + r.Path
}
