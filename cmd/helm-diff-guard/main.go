package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ahmed-i-badawi/helm-diff-guard/internal/guard"
	"github.com/ahmed-i-badawi/helm-diff-guard/internal/yaml"
)

const version = "0.1.0"

type kindListFlag []string

func (k *kindListFlag) String() string {
	return strings.Join(*k, ",")
}

func (k *kindListFlag) Set(val string) error {
	for _, part := range strings.Split(val, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			*k = append(*k, trimmed)
		}
	}
	return nil
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("helm-diff-guard", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var beforePath string
	var afterPath string
	var format string
	var failOnIssues bool
	var showVersion bool
	var ignoreKinds kindListFlag

	fs.StringVar(&beforePath, "before", "", "path to baseline rendered YAML/JSON manifest")
	fs.StringVar(&afterPath, "after", "", "path to candidate rendered YAML/JSON manifest")
	fs.StringVar(&format, "format", "text", "output format: text, json, or github")
	fs.BoolVar(&failOnIssues, "fail-on-issues", true, "exit 1 when dangerous diffs are detected")
	fs.Var(&ignoreKinds, "ignore-kind", "comma-separated Kubernetes kinds to skip during diff checks")
	fs.BoolVar(&showVersion, "version", false, "print version and exit")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if showVersion {
		fmt.Fprintf(stdout, "helm-diff-guard v%s\n", version)
		return 0
	}

	pos := fs.Args()
	if beforePath == "" && len(pos) >= 1 {
		beforePath = pos[0]
	}
	if afterPath == "" && len(pos) >= 2 {
		afterPath = pos[1]
	}
	if beforePath == "" || afterPath == "" {
		fmt.Fprintln(stderr, "usage: helm-diff-guard --before <file> --after <file> [--format=text|json|github] [--fail-on-issues=true] [--ignore-kind=Kind1,Kind2]")
		return 2
	}

	beforeBytes, err := os.ReadFile(beforePath)
	if err != nil {
		fmt.Fprintf(stderr, "read before manifest: %v\n", err)
		return 2
	}
	afterBytes, err := os.ReadFile(afterPath)
	if err != nil {
		fmt.Fprintf(stderr, "read after manifest: %v\n", err)
		return 2
	}

	beforeDocs, err := yaml.ParseManifests(beforeBytes)
	if err != nil {
		fmt.Fprintf(stderr, "parse before manifest: %v\n", err)
		return 2
	}
	afterDocs, err := yaml.ParseManifests(afterBytes)
	if err != nil {
		fmt.Fprintf(stderr, "parse after manifest: %v\n", err)
		return 2
	}

	report := guard.CompareWithOptions(beforeDocs, afterDocs, guard.Options{IgnoreKinds: ignoreKinds})
	if err := guard.WriteReport(stdout, report, format); err != nil {
		fmt.Fprintf(stderr, "write report: %v\n", err)
		return 2
	}

	if failOnIssues && len(report.Findings) > 0 {
		return 1
	}
	return 0
}
