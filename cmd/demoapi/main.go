// Command demoapi serves the demo notes API, optionally with planted bugs.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/Kage7047/crosstenant/demo"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	bugs := flag.String("bugs", "", `planted bugs to enable: comma-separated names, "all", or empty for none`)
	flag.Parse()

	enabled, err := parseBugs(*bugs)
	if err != nil {
		fmt.Fprintln(os.Stderr, "demoapi:", err)
		os.Exit(2)
	}
	log.Printf("demoapi listening on %s (bugs: %q)", *addr, *bugs)
	log.Fatal(http.ListenAndServe(*addr, demo.New(enabled)))
}

func parseBugs(spec string) (map[string]bool, error) {
	enabled := map[string]bool{}
	if spec == "all" {
		for _, b := range demo.Bugs {
			enabled[b] = true
		}
		return enabled, nil
	}
	known := map[string]bool{}
	for _, b := range demo.Bugs {
		known[b] = true
	}
	for _, name := range strings.Split(spec, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !known[name] {
			return nil, fmt.Errorf("unknown bug %q", name)
		}
		enabled[name] = true
	}
	return enabled, nil
}
