// Package cli implements the branch-overlap command line.
package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/AutumnTrace/branch-overlap/internal/fixture"
	"github.com/AutumnTrace/branch-overlap/internal/gitcmd"
	"github.com/AutumnTrace/branch-overlap/internal/overlap"
	"github.com/AutumnTrace/branch-overlap/internal/report"
)

// Exit statuses.
const (
	ExitOK       = 0 // check completed, no pair conflicts
	ExitConflict = 1 // check completed, at least one pair would conflict
	ExitError    = 2 // invalid input or an operational failure
)

const usage = `branch-overlap compares local branches cut from the same base: which paths
each pair of branches changed, and whether Git would merge the pair without a
textual conflict. Only committed branch tips are compared.

Usage:
  branch-overlap check [--json] [--repo DIR] <base> <branch> <branch> [<branch>...]
  branch-overlap demo-repo <dir>
  branch-overlap version

check options:
  --json      write a versioned JSON report instead of a table
  --repo DIR  run against the repository at DIR (default: current directory)

Exit status of check:
  0  every pair merges without a textual conflict
  1  at least one pair would conflict
  2  invalid input or an operational failure (details on stderr)

demo-repo creates a small repository with main, feature/login, feature/billing
and feature/docs in <dir>, for trying check without touching real work.
`

// Options are the process-level inputs to Run.
type Options struct {
	Stdout, Stderr io.Writer
	// Version is printed by `version` and recorded in JSON reports.
	Version string
	// Git is the git executable; empty means "git" on PATH.
	Git string
	// GitEnv is the environment for git; nil inherits the process's.
	GitEnv []string
}

// Run executes the command line args (without the program name) and returns
// the exit status.
func Run(ctx context.Context, args []string, o Options) int {
	if len(args) == 0 {
		fmt.Fprint(o.Stderr, usage)
		return ExitError
	}
	switch args[0] {
	case "check":
		return runCheck(ctx, args[1:], o)
	case "demo-repo":
		return runDemo(ctx, args[1:], o)
	case "version", "--version", "-version":
		fmt.Fprintf(o.Stdout, "branch-overlap %s\n", o.Version)
		return ExitOK
	case "help", "-h", "--help", "-help":
		fmt.Fprint(o.Stdout, usage)
		return ExitOK
	default:
		return usageError(o, "unknown command %q", args[0])
	}
}

func usageError(o Options, format string, a ...any) int {
	fmt.Fprintf(o.Stderr, "branch-overlap: %s\n\n", fmt.Sprintf(format, a...))
	fmt.Fprint(o.Stderr, usage)
	return ExitError
}

func fail(o Options, err error) int {
	fmt.Fprintf(o.Stderr, "branch-overlap: %v\n", err)
	return ExitError
}

func runCheck(ctx context.Context, args []string, o Options) int {
	var (
		asJSON     bool
		repo       string
		positional []string
	)
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			positional = append(positional, args[i+1:]...)
			i = len(args)
		case a == "--json":
			asJSON = true
		case a == "--repo":
			if i+1 >= len(args) {
				return usageError(o, "--repo needs a directory")
			}
			i++
			repo = args[i]
		case strings.HasPrefix(a, "--repo="):
			repo = strings.TrimPrefix(a, "--repo=")
		case a == "-h" || a == "--help":
			fmt.Fprint(o.Stdout, usage)
			return ExitOK
		case strings.HasPrefix(a, "-"):
			return usageError(o, "unknown option %q", a)
		default:
			positional = append(positional, a)
		}
	}
	if len(positional) < 3 {
		return usageError(o, "check needs a base and at least two branches")
	}

	git := &gitcmd.Runner{Path: o.Git, Dir: repo, Env: o.GitEnv}
	rep, err := overlap.Check(ctx, git, overlap.Request{Base: positional[0], Branches: positional[1:]})
	if err != nil {
		return fail(o, err)
	}
	if asJSON {
		err = report.WriteJSON(o.Stdout, rep, o.Version)
	} else {
		err = report.WriteTable(o.Stdout, rep)
	}
	if err != nil {
		return fail(o, fmt.Errorf("writing the report: %w", err))
	}
	if rep.Conflicting() > 0 {
		return ExitConflict
	}
	return ExitOK
}

func runDemo(ctx context.Context, args []string, o Options) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return usageError(o, "demo-repo needs exactly one directory")
	}
	dir := args[0]
	if _, err := fixture.Demo(ctx, dir); err != nil {
		return fail(o, fmt.Errorf("creating the demo repository: %w", err))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Created a demo repository in %s. Its content is invented for the demo.\n\n", dir)
	for _, d := range fixture.DemoDescription {
		fmt.Fprintf(&b, "  %-15s  %s\n", d[0], d[1])
	}
	fmt.Fprintf(&b, "\nTry:\n  cd %s\n  branch-overlap check %s %s\n", dir, fixture.DemoBase, strings.Join(fixture.DemoBranches, " "))
	fmt.Fprint(o.Stdout, b.String())
	return ExitOK
}
