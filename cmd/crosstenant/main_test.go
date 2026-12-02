package main

import (
	"io"
	"testing"

	"github.com/Kage7047/crosstenant"
)

func TestExitStatus(t *testing.T) {
	finding := crosstenant.Result{Route: "GET /notes/{id}", Caller: "b", Status: crosstenant.Finding}
	untested := crosstenant.Result{Route: "GET /export/{id}", Caller: "a", Status: crosstenant.BaselineFailed}
	for name, tc := range map[string]struct {
		results []crosstenant.Result
		want    int
	}{
		"clean":                        {nil, 0},
		"finding":                      {[]crosstenant.Result{finding}, 1},
		"untested route is not a pass": {[]crosstenant.Result{untested}, 3},
		"finding wins over untested":   {[]crosstenant.Result{untested, finding}, 1},
	} {
		if got := report(io.Discard, tc.results); got != tc.want {
			t.Errorf("%s: exit %d, want %d", name, got, tc.want)
		}
	}
}
