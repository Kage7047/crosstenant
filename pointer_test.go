package crosstenant

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestPointer(t *testing.T) {
	doc := []byte(`{"id":"7","a":{"b":{"c":true}},"items":[{"n":1},{"n":2}],"x/y":"slash","m~n":"tilde"}`)
	tests := []struct {
		ptr  string
		want any
	}{
		{"/id", "7"},
		{"/a/b/c", true},
		{"/items/1/n", json.Number("2")},
		{"/x~1y", "slash"},
		{"/m~0n", "tilde"},
	}
	for _, tc := range tests {
		t.Run(tc.ptr, func(t *testing.T) {
			got, err := Pointer(doc, tc.ptr)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestPointerErrors(t *testing.T) {
	doc := []byte(`{"id":"7","items":[{"n":1}]}`)
	for _, ptr := range []string{"id", "/missing", "/items/5/n", "/items/x", "/id/deeper"} {
		if _, err := Pointer(doc, ptr); err == nil {
			t.Errorf("Pointer(%q): want error", ptr)
		}
	}
}

func TestFillEscapesIDsFromTheServer(t *testing.T) {
	got := fill("/notes/{note}/export", map[string]string{"note": "../admin?x=1"})
	if want := "/notes/..%2Fadmin%3Fx=1/export"; got != want {
		t.Fatalf("fill = %q, want %q", got, want)
	}
}
