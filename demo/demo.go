// Package demo is a small in-memory notes API with planted authorization bugs.
// It gives crosstenant a target whose correct answers are known.
package demo

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Bugs lists the planted bugs New understands.
var Bugs = []string{
	"get-no-owner-check",
	"put-owner-from-body",
	"delete-404-but-deletes",
	"list-trusts-owner-param",
	"export-no-auth",
	"share-no-owner-check",
}

var tokens = map[string]string{"token-a": "a", "token-b": "b"}

type note struct {
	ID     string `json:"id"`
	Owner  string `json:"owner"`
	Title  string `json:"title"`
	Text   string `json:"text"`
	shared map[string]bool
}

func (n *note) visibleTo(who string) bool {
	return n.Owner == who || n.shared[who]
}

type api struct {
	bugs  map[string]bool
	mu    sync.Mutex
	next  int
	notes []*note
}

// New returns the notes API. With no bugs enabled, every request needs a valid
// token, and a note the caller does not own (or has not been shared with them)
// returns 404. Each key in bugs enables one planted bug.
func New(bugs map[string]bool) http.Handler {
	a := &api{bugs: bugs, next: 1}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /notes", a.create)
	mux.HandleFunc("GET /notes", a.list)
	mux.HandleFunc("GET /notes/{id}", a.get)
	mux.HandleFunc("PUT /notes/{id}", a.update)
	mux.HandleFunc("DELETE /notes/{id}", a.remove)
	mux.HandleFunc("GET /notes/{id}/export", a.export)
	mux.HandleFunc("POST /notes/{id}/share", a.share)
	return mux
}

// caller returns the tenant behind the request's bearer token.
func caller(r *http.Request) (string, bool) {
	who, ok := tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	return who, ok
}

func (a *api) find(id string) *note {
	for _, n := range a.notes {
		if n.ID == id {
			return n
		}
	}
	return nil
}

func (a *api) drop(n *note) {
	for i, m := range a.notes {
		if m == n {
			a.notes = append(a.notes[:i], a.notes[i+1:]...)
			return
		}
	}
}

func (a *api) create(w http.ResponseWriter, r *http.Request) {
	who, ok := caller(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var in struct {
		Title string `json:"title"`
		Text  string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	n := &note{ID: strconv.Itoa(a.next), Owner: who, Title: in.Title, Text: in.Text}
	a.next++
	a.notes = append(a.notes, n)
	writeJSON(w, http.StatusCreated, n)
}

// list returns the caller's notes, or the notes of ?owner=X. The fixed version
// answers 404 for another tenant's owner; the planted bug answers with their notes.
func (a *api) list(w http.ResponseWriter, r *http.Request) {
	who, ok := caller(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	target := who
	if owner := r.URL.Query().Get("owner"); owner != "" {
		if !a.bugs["list-trusts-owner-param"] && owner != who {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		target = owner
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []*note{}
	for _, n := range a.notes {
		if n.Owner == target {
			out = append(out, n)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *api) get(w http.ResponseWriter, r *http.Request) {
	who, ok := caller(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	n := a.find(r.PathValue("id"))
	if n == nil || (!a.bugs["get-no-owner-check"] && !n.visibleTo(who)) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, n)
}

// update checks the token only when put-owner-from-body is planted.
func (a *api) update(w http.ResponseWriter, r *http.Request) {
	who, ok := caller(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var in struct {
		Title *string `json:"title"`
		Text  *string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	n := a.find(r.PathValue("id"))
	if n == nil || (!a.bugs["put-owner-from-body"] && n.Owner != who) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if in.Title != nil {
		n.Title = *in.Title
	}
	if in.Text != nil {
		n.Text = *in.Text
	}
	writeJSON(w, http.StatusOK, n)
}

// remove deletes before checking the owner when delete-404-but-deletes is
// planted: the caller gets 404, but the note is gone.
func (a *api) remove(w http.ResponseWriter, r *http.Request) {
	who, ok := caller(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	n := a.find(r.PathValue("id"))
	if n == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if a.bugs["delete-404-but-deletes"] {
		a.drop(n)
	}
	if n.Owner != who {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	a.drop(n)
	w.WriteHeader(http.StatusNoContent)
}

// export skips both authentication and the owner check when export-no-auth is
// planted.
func (a *api) export(w http.ResponseWriter, r *http.Request) {
	who, ok := caller(r)
	bug := a.bugs["export-no-auth"]
	if !ok && !bug {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	n := a.find(r.PathValue("id"))
	if n == nil || (!bug && !n.visibleTo(who)) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "%s\n\n%s\n", n.Title, n.Text)
}

// share checks the owner only when share-no-owner-check is not planted.
func (a *api) share(w http.ResponseWriter, r *http.Request) {
	who, ok := caller(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var in struct {
		With string `json:"with"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if tokenFor(in.With) == "" {
		http.Error(w, "unknown tenant", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	n := a.find(r.PathValue("id"))
	if n == nil || (!a.bugs["share-no-owner-check"] && n.Owner != who) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if n.shared == nil {
		n.shared = map[string]bool{}
	}
	n.shared[in.With] = true
	w.WriteHeader(http.StatusNoContent)
}

// tokenFor maps a tenant name back to its token, or "" if the name is unknown.
func tokenFor(tenant string) string {
	for tok, who := range tokens {
		if who == tenant {
			return tok
		}
	}
	return ""
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
