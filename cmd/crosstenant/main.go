// Command crosstenant replays an API's routes as a second tenant and as an
// anonymous caller, and reports routes that expose or change the first
// tenant's data.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/Kage7047/crosstenant"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("crosstenant", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "JSON config file (required)")
	base := fs.String("base", "", "base URL of the API, e.g. http://localhost:8080 (required)")
	tokenA := fs.String("token-a", "", "bearer token for tenant A")
	tokenB := fs.String("token-b", "", "bearer token for tenant B")
	tokenAEnv := fs.String("token-a-env", "", "environment variable holding tenant A's token")
	tokenBEnv := fs.String("token-b-env", "", "environment variable holding tenant B's token")
	allowWrites := fs.Bool("allow-writes", false, "run PUT, POST and DELETE routes; these change data on the target")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	a, err := token("a", *tokenA, *tokenAEnv)
	if err != nil {
		return usage(stderr, err)
	}
	b, err := token("b", *tokenB, *tokenBEnv)
	if err != nil {
		return usage(stderr, err)
	}
	if *configPath == "" || *base == "" {
		return usage(stderr, errors.New("-config and -base are required"))
	}
	if u, err := url.Parse(*base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return usage(stderr, fmt.Errorf("-base %q must be an http or https URL", *base))
	}
	cfg, err := crosstenant.LoadConfig(*configPath)
	if err != nil {
		return usage(stderr, err)
	}

	tester := crosstenant.Tester{
		BaseURL:     strings.TrimRight(*base, "/"),
		TokenA:      a,
		TokenB:      b,
		AllowWrites: *allowWrites,
	}
	results, err := tester.Run(cfg)
	if err != nil {
		return usage(stderr, err)
	}
	return report(stdout, results)
}

// token takes a token from a flag or from the environment variable named by
// envName. Giving both is an error.
func token(tenant, value, envName string) (string, error) {
	if value != "" && envName != "" {
		return "", fmt.Errorf("tenant %s: give -token-%s or -token-%s-env, not both", tenant, tenant, tenant)
	}
	if envName != "" {
		value = os.Getenv(envName)
	}
	if value == "" {
		return "", fmt.Errorf("tenant %s: no token (set -token-%s-env or -token-%s)", tenant, tenant, tenant)
	}
	return value, nil
}

func usage(stderr io.Writer, err error) int {
	fmt.Fprintln(stderr, "crosstenant:", err)
	return 2
}

func report(w io.Writer, results []crosstenant.Result) int {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ROUTE\tCALLER\tRESULT\tEVIDENCE")
	var findings, failed, skipped int
	for _, r := range results {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.Route, r.Caller, r.Status, r.Evidence)
		switch r.Status {
		case crosstenant.Finding:
			findings++
		case crosstenant.BaselineFailed:
			failed++
		case crosstenant.Skipped:
			skipped++
		}
	}
	tw.Flush()
	fmt.Fprintf(w, "\n%d finding(s), %d baseline failure(s), %d skipped\n", findings, failed, skipped)
	if findings > 0 {
		return 1
	}
	if failed > 0 {
		return 3 // a route whose baseline failed was never tested: not a pass
	}
	return 0
}
