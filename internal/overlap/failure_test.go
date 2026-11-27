package overlap_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AutumnTrace/branch-overlap/internal/fixture"
	"github.com/AutumnTrace/branch-overlap/internal/gitcmd"
	"github.com/AutumnTrace/branch-overlap/internal/overlap"
)

// fakeGit passes commands to a real repository unless intercept answers them.
type fakeGit struct {
	real      overlap.Git
	intercept func(args []string) (gitcmd.Result, bool)
}

func (f fakeGit) Run(ctx context.Context, args ...string) (gitcmd.Result, error) {
	if res, ok := f.intercept(args); ok {
		return res, nil
	}
	return f.real.Run(ctx, args...)
}

func demo(t *testing.T) *fixture.Repo {
	t.Helper()
	r, err := fixture.Demo(t.Context(), filepath.Join(t.TempDir(), "demo"))
	must(t, err)
	return r
}

// A merge-tree run that fails outright (status 128 here) is an operational
// error, never mistaken for a predicted conflict.
func TestMergeTreeFailureIsNotAConflict(t *testing.T) {
	t.Parallel()
	r := demo(t)
	git := fakeGit{real: r.Runner(), intercept: func(args []string) (gitcmd.Result, bool) {
		if args[0] == "merge-tree" && args[len(args)-1] != args[len(args)-2] { // not the probe
			return gitcmd.Result{ExitCode: 128, Stderr: []byte("fatal: unable to read tree 1234\n")}, true
		}
		return gitcmd.Result{}, false
	}}
	rep, err := checkWith(t, r, git, fixture.DemoBase, fixture.DemoBranches...)
	if rep != nil || err == nil || overlap.IsInputError(err) {
		t.Fatalf("want an operational error, got report %v, err %v", rep, err)
	}
	for _, want := range []string{"simulating the merge", "status 128", "unable to read tree"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

// Exit status 1 with output that is not merge-tree's format is also an
// operational error.
func TestUnparsableConflictOutputIsAnError(t *testing.T) {
	t.Parallel()
	r := demo(t)
	git := fakeGit{real: r.Runner(), intercept: func(args []string) (gitcmd.Result, bool) {
		if args[0] == "merge-tree" && args[len(args)-1] != args[len(args)-2] {
			return gitcmd.Result{ExitCode: 1, Stdout: []byte("usage: git merge-tree ...\n")}, true
		}
		return gitcmd.Result{}, false
	}}
	_, err := checkWith(t, r, git, fixture.DemoBase, fixture.DemoBranches...)
	if err == nil || overlap.IsInputError(err) {
		t.Fatalf("want an operational error, got %v", err)
	}
}

func TestOldGitIsRejectedAtStartup(t *testing.T) {
	t.Parallel()
	r := demo(t)
	calls := 0
	git := fakeGit{real: r.Runner(), intercept: func(args []string) (gitcmd.Result, bool) {
		calls++
		if args[0] == "version" {
			return gitcmd.Result{Stdout: []byte("git version 2.37.7\n")}, true
		}
		return gitcmd.Result{}, false
	}}
	_, err := checkWith(t, r, git, fixture.DemoBase, fixture.DemoBranches...)
	if err == nil || !strings.Contains(err.Error(), "2.38") {
		t.Fatalf("want a too-old error naming 2.38, got %v", err)
	}
	if calls != 1 {
		t.Errorf("ran %d git commands before giving up, want 1", calls)
	}
}

// A Git that claims a new version but rejects the merge-tree options fails
// the startup probe with one clear message.
func TestMergeTreeProbe(t *testing.T) {
	t.Parallel()
	r := demo(t)
	git := fakeGit{real: r.Runner(), intercept: func(args []string) (gitcmd.Result, bool) {
		if args[0] == "merge-tree" {
			return gitcmd.Result{ExitCode: 129, Stderr: []byte("error: unknown option `write-tree'\nusage: git merge-tree ...\n")}, true
		}
		return gitcmd.Result{}, false
	}}
	_, err := checkWith(t, r, git, fixture.DemoBase, fixture.DemoBranches...)
	if err == nil || !strings.Contains(err.Error(), "cannot run `git merge-tree --write-tree") || !strings.Contains(err.Error(), "unknown option") {
		t.Fatalf("want a probe error, got %v", err)
	}
}

func TestMissingGitExecutable(t *testing.T) {
	t.Parallel()
	git := &gitcmd.Runner{Path: filepath.Join(t.TempDir(), "no-git-here")}
	_, err := overlap.Check(t.Context(), git, overlap.Request{Base: "main", Branches: []string{"a", "b"}})
	if err == nil || overlap.IsInputError(err) || !strings.Contains(err.Error(), "cannot run git") {
		t.Fatalf("want a cannot-run-git error, got %v", err)
	}
}
