package overlap_test

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/AutumnTrace/branch-overlap/internal/fixture"
	"github.com/AutumnTrace/branch-overlap/internal/gitcmd"
	"github.com/AutumnTrace/branch-overlap/internal/overlap"
)

// These tests build real repositories with the installed git and run the
// check against them. Every call goes through check(), which also asserts
// that refs, HEAD, the index, the working tree status and the worktree list
// are byte-for-byte the same afterwards.

const notes = "line 1\nline 2\nline 3\nline 4\nline 5\nline 6\nline 7\nline 8\nline 9\nline 10\nline 11\nline 12\n"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// newRepo creates a repository whose main branch has notes.txt plus extra.
func newRepo(t *testing.T, extra map[string]string) *fixture.Repo {
	t.Helper()
	r, err := fixture.Init(t.Context(), filepath.Join(t.TempDir(), "repo"))
	must(t, err)
	files := map[string]string{"notes.txt": notes}
	for k, v := range extra {
		files[k] = v
	}
	must(t, r.Apply(t.Context(), fixture.Step{Msg: "base", Write: files}))
	return r
}

// branch creates name from main, applies steps on it and returns to main.
func branch(t *testing.T, r *fixture.Repo, name string, steps ...fixture.Step) {
	t.Helper()
	must(t, r.Branch(t.Context(), name, "main"))
	must(t, r.Apply(t.Context(), steps...))
	must(t, r.Switch(t.Context(), "main"))
}

func edit(path, content, msg string) fixture.Step {
	return fixture.Step{Msg: msg, Write: map[string]string{path: content}}
}

func check(t *testing.T, r *fixture.Repo, base string, branches ...string) (*overlap.Report, error) {
	t.Helper()
	return checkWith(t, r, r.Runner(), base, branches...)
}

func checkWith(t *testing.T, r *fixture.Repo, git overlap.Git, base string, branches ...string) (*overlap.Report, error) {
	t.Helper()
	ctx := t.Context()
	files := []string{"notes.txt", "unrelated.txt", "staged.txt", "scratch.txt"}
	before, err := r.Snapshot(ctx, files...)
	must(t, err)
	rep, checkErr := overlap.Check(ctx, git, overlap.Request{Base: base, Branches: branches})
	after, err := r.Snapshot(ctx, files...)
	must(t, err)
	if d := before.Diff(after); d != "" {
		t.Fatalf("the check changed the repository:\n%s", d)
	}
	return rep, checkErr
}

func onlyPair(t *testing.T, rep *overlap.Report) overlap.Pair {
	t.Helper()
	if len(rep.Pairs) != 1 {
		t.Fatalf("want 1 pair, got %d", len(rep.Pairs))
	}
	return rep.Pairs[0]
}

func equal(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %#v\nwant %#v", what, got, want)
	}
}

func lineEdited(n int, text string) string {
	return strings.Replace(notes, fmt.Sprintf("line %d\n", n), text+"\n", 1)
}

func TestDisjointEdits(t *testing.T) {
	t.Parallel()
	r := newRepo(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	branch(t, r, "feature/a", edit("a.txt", "a changed\n", "edit a"))
	branch(t, r, "feature/b", edit("b.txt", "b changed\n", "edit b"))

	rep, err := check(t, r, "main", "feature/a", "feature/b")
	must(t, err)
	p := onlyPair(t, rep)
	equal(t, "merge", p.Merge, overlap.Clean)
	equal(t, "overlap", p.OverlapPaths, []string{})
	equal(t, "conflict paths", p.ConflictPaths, []string{})
	equal(t, "changed by feature/a", rep.Branches[0].ChangedPaths, []string{"a.txt"})
	equal(t, "changed by feature/b", rep.Branches[1].ChangedPaths, []string{"b.txt"})
	if rep.Conflicting() != 0 {
		t.Errorf("Conflicting() = %d, want 0", rep.Conflicting())
	}
}

func TestSameFileDifferentLinesMergesCleanly(t *testing.T) {
	t.Parallel()
	r := newRepo(t, nil)
	branch(t, r, "feature/a", edit("notes.txt", lineEdited(2, "line 2 from a"), "edit line 2"))
	branch(t, r, "feature/b", edit("notes.txt", lineEdited(10, "line 10 from b"), "edit line 10"))

	rep, err := check(t, r, "main", "feature/a", "feature/b")
	must(t, err)
	p := onlyPair(t, rep)
	equal(t, "merge", p.Merge, overlap.Clean)
	equal(t, "overlap", p.OverlapPaths, []string{"notes.txt"})
	equal(t, "conflict paths", p.ConflictPaths, []string{})

	// The merged tree really contains both edits.
	blob, err := r.Git(t.Context(), "cat-file", "-p", p.MergedTree+":notes.txt")
	must(t, err)
	if !strings.Contains(blob, "line 2 from a") || !strings.Contains(blob, "line 10 from b") {
		t.Errorf("merged notes.txt lacks an edit:\n%s", blob)
	}
}

func TestSameLineConflict(t *testing.T) {
	t.Parallel()
	r := newRepo(t, nil)
	branch(t, r, "feature/a", edit("notes.txt", lineEdited(5, "line 5 says yes"), "yes"))
	branch(t, r, "feature/b", edit("notes.txt", lineEdited(5, "line 5 says no"), "no"))

	rep, err := check(t, r, "main", "feature/a", "feature/b")
	must(t, err)
	p := onlyPair(t, rep)
	equal(t, "merge", p.Merge, overlap.Conflict)
	equal(t, "overlap", p.OverlapPaths, []string{"notes.txt"})
	equal(t, "conflict paths", p.ConflictPaths, []string{"notes.txt"})
	equal(t, "conflicts", p.Conflicts, []overlap.ConflictDetail{{Type: "CONFLICT (contents)", Paths: []string{"notes.txt"}}})
	if rep.Conflicting() != 1 {
		t.Errorf("Conflicting() = %d, want 1", rep.Conflicting())
	}
}

// One branch renames a file and edits a line; the other edits the same line
// at the old path. Git follows the rename, so the conflict is reported at the
// new path, which only one branch touched.
func TestRenameEditConflictsAtTheNewPath(t *testing.T) {
	t.Parallel()
	const conf = "name = shop\nport = 8080\nmode = dev\n"
	r := newRepo(t, map[string]string{"settings conf.txt": conf})
	branch(t, r, "feature/move", fixture.Step{
		Msg:   "move settings",
		Move:  [][2]string{{"settings conf.txt", "config/settings conf.txt"}},
		Write: map[string]string{"config/settings conf.txt": "name = shop\nport = 9090\nmode = dev\n"},
	})
	branch(t, r, "feature/port", edit("settings conf.txt", "name = shop\nport = 7070\nmode = dev\n", "port 7070"))

	rep, err := check(t, r, "main", "feature/move", "feature/port")
	must(t, err)
	p := onlyPair(t, rep)
	equal(t, "merge", p.Merge, overlap.Conflict)
	equal(t, "overlap", p.OverlapPaths, []string{"settings conf.txt"})
	equal(t, "conflict paths", p.ConflictPaths, []string{"config/settings conf.txt"})
	if slices.Contains(p.OverlapPaths, p.ConflictPaths[0]) {
		t.Errorf("conflict path %q should not be a shared path", p.ConflictPaths[0])
	}
}

// A directory rename on one branch and a new file in the old directory on the
// other share no path at all, yet Git reports a conflict.
func TestDirectoryRenameConflictWithNoSharedPath(t *testing.T) {
	t.Parallel()
	r := newRepo(t, map[string]string{"lib/a.txt": "a\n", "lib/b.txt": "b\n"})
	branch(t, r, "feature/rename", fixture.Step{
		Msg:  "lib -> pkg",
		Move: [][2]string{{"lib/a.txt", "pkg/a.txt"}, {"lib/b.txt", "pkg/b.txt"}},
	})
	branch(t, r, "feature/add", edit("lib/c.txt", "c\n", "add lib/c.txt"))

	rep, err := check(t, r, "main", "feature/rename", "feature/add")
	must(t, err)
	p := onlyPair(t, rep)
	equal(t, "merge", p.Merge, overlap.Conflict)
	equal(t, "overlap", p.OverlapPaths, []string{})
	equal(t, "conflict paths", p.ConflictPaths, []string{"pkg/c.txt"})
	if len(p.Conflicts) != 1 || !strings.HasPrefix(p.Conflicts[0].Type, "CONFLICT (directory rename") {
		t.Errorf("conflicts = %#v, want one directory-rename conflict", p.Conflicts)
	}
}

func TestPathsWithSpacesAndNonASCII(t *testing.T) {
	t.Parallel()
	const guide = "# Getting started\n\nStep one.\n"
	const menu = "soup\nbread\ncoffee\ntea\ncake\nwater\n"
	r := newRepo(t, map[string]string{
		"docs/getting started.md": guide,
		"menu/café menu.txt":      menu,
	})
	branch(t, r, "feature/a",
		edit("docs/getting started.md", "# Getting started\n\nStep one, from a.\n", "a: guide"),
		edit("menu/café menu.txt", strings.Replace(menu, "soup", "onion soup", 1), "a: menu"))
	branch(t, r, "feature/b",
		edit("docs/getting started.md", "# Getting started\n\nStep one, from b.\n", "b: guide"),
		edit("menu/café menu.txt", strings.Replace(menu, "water", "still water", 1), "b: menu"))

	rep, err := check(t, r, "main", "feature/a", "feature/b")
	must(t, err)
	p := onlyPair(t, rep)
	equal(t, "merge", p.Merge, overlap.Conflict)
	equal(t, "overlap", p.OverlapPaths, []string{"docs/getting started.md", "menu/café menu.txt"})
	equal(t, "conflict paths", p.ConflictPaths, []string{"docs/getting started.md"})
	equal(t, "conflict detail paths", p.Conflicts[0].Paths, []string{"docs/getting started.md"})
}

func TestMissingBranchIsInvalidInput(t *testing.T) {
	t.Parallel()
	r := newRepo(t, nil)
	branch(t, r, "feature/a", edit("notes.txt", lineEdited(1, "x"), "x"))

	rep, err := check(t, r, "main", "feature/a", "feature/missing")
	if rep != nil || !overlap.IsInputError(err) {
		t.Fatalf("want an input error, got report %v, err %v", rep, err)
	}
	if !strings.Contains(err.Error(), "feature/missing") {
		t.Errorf("error does not name the branch: %v", err)
	}
}

func TestRemoteTrackingBranchIsNotLocal(t *testing.T) {
	t.Parallel()
	r := newRepo(t, nil)
	branch(t, r, "feature/a", edit("notes.txt", lineEdited(1, "x"), "x"))
	head, err := r.Git(t.Context(), "rev-parse", "feature/a")
	must(t, err)
	_, err = r.Git(t.Context(), "update-ref", "refs/remotes/origin/feature/b", strings.TrimSpace(head))
	must(t, err)

	_, err = check(t, r, "main", "feature/a", "origin/feature/b")
	if !overlap.IsInputError(err) || !strings.Contains(err.Error(), "not a local branch") {
		t.Fatalf("want a not-a-local-branch error, got %v", err)
	}
}

func TestBaseMustBeAnAncestor(t *testing.T) {
	t.Parallel()
	r := newRepo(t, nil)
	first, err := r.Git(t.Context(), "rev-parse", "main")
	must(t, err)
	branch(t, r, "feature/a", edit("notes.txt", lineEdited(1, "a"), "a"))
	branch(t, r, "feature/b", edit("notes.txt", lineEdited(12, "b"), "b"))
	// main moves on after the branches were cut.
	must(t, r.Apply(t.Context(), edit("later.txt", "later\n", "later on main")))

	_, err = check(t, r, "main", "feature/a", "feature/b")
	if !overlap.IsInputError(err) || !strings.Contains(err.Error(), "not an ancestor") {
		t.Fatalf("want a not-an-ancestor error, got %v", err)
	}

	// Any revision that names the fork point works as the base.
	_, err = r.Git(t.Context(), "tag", "fork-point", strings.TrimSpace(first))
	must(t, err)
	for _, base := range []string{strings.TrimSpace(first), "fork-point", "main~1"} {
		rep, err := check(t, r, base, "feature/a", "feature/b")
		must(t, err)
		equal(t, "base commit for "+base, rep.Base.Commit, strings.TrimSpace(first))
	}

	_, err = check(t, r, "no-such-base", "feature/a", "feature/b")
	if !overlap.IsInputError(err) || !strings.Contains(err.Error(), "does not name a commit") {
		t.Fatalf("want a bad-base error, got %v", err)
	}
}

func TestRequestValidation(t *testing.T) {
	t.Parallel()
	cases := map[string]overlap.Request{
		"one branch":        {Base: "main", Branches: []string{"a"}},
		"duplicate":         {Base: "main", Branches: []string{"a", "b", "a"}},
		"duplicate spelled": {Base: "main", Branches: []string{"a", "refs/heads/a"}},
		"empty base":        {Base: " ", Branches: []string{"a", "b"}},
		"empty branch":      {Base: "main", Branches: []string{"a", ""}},
	}
	for name, req := range cases {
		// No git at all: validation happens before any command runs.
		_, err := overlap.Check(context.Background(), &gitcmd.Runner{Path: "git-is-not-needed-here"}, req)
		if !overlap.IsInputError(err) {
			t.Errorf("%s: want an input error, got %v", name, err)
		}
	}
}

func TestNotARepository(t *testing.T) {
	t.Parallel()
	runner := &gitcmd.Runner{Dir: t.TempDir(), Env: append(fixture.Env(), "GIT_CEILING_DIRECTORIES="+filepath.Dir(t.TempDir()))}
	_, err := overlap.Check(t.Context(), runner, overlap.Request{Base: "main", Branches: []string{"a", "b"}})
	if !overlap.IsInputError(err) || !strings.Contains(err.Error(), "not a Git repository") {
		t.Fatalf("want a not-a-repository error, got %v", err)
	}
}

// Uncommitted work in the checkout the tool runs from is left exactly as it
// was: an unstaged edit, a staged edit and an untracked file.
func TestDirtyWorkingTreeSurvives(t *testing.T) {
	t.Parallel()
	r := newRepo(t, map[string]string{"unrelated.txt": "keep me\n", "staged.txt": "stage me\n"})
	branch(t, r, "feature/a", edit("notes.txt", lineEdited(5, "a"), "a"))
	branch(t, r, "feature/b", edit("notes.txt", lineEdited(5, "b"), "b"))
	must(t, r.Write("unrelated.txt", "keep me\nunsaved edit\n"))
	must(t, r.Write("staged.txt", "stage me\nstaged edit\n"))
	_, err := r.Git(t.Context(), "add", "staged.txt")
	must(t, err)
	must(t, r.Write("scratch.txt", "untracked\n"))

	rep, err := check(t, r, "main", "feature/a", "feature/b") // asserts the snapshot
	must(t, err)
	equal(t, "merge", onlyPair(t, rep).Merge, overlap.Conflict)

	status, err := r.Git(t.Context(), "status", "--porcelain=v1")
	must(t, err)
	for _, want := range []string{" M unrelated.txt", "M  staged.txt", "?? scratch.txt"} {
		if !strings.Contains(status, want) {
			t.Errorf("status lost %q:\n%s", want, status)
		}
	}
}

// The motivating setup: one repository, several linked worktrees. The check
// can run from any of them, sees committed tips only, and leaves every
// worktree as it was.
func TestRunsFromALinkedWorktree(t *testing.T) {
	t.Parallel()
	r := newRepo(t, nil)
	branch(t, r, "feature/a", edit("notes.txt", lineEdited(2, "a"), "a"))
	branch(t, r, "feature/b", edit("notes.txt", lineEdited(11, "b"), "b"))
	root := filepath.Dir(r.Dir)
	wtA, wtB := filepath.Join(root, "wt-a"), filepath.Join(root, "wt-b")
	_, err := r.Git(t.Context(), "worktree", "add", "--quiet", wtA, "feature/a")
	must(t, err)
	_, err = r.Git(t.Context(), "worktree", "add", "--quiet", wtB, "feature/b")
	must(t, err)
	a := fixture.Open(wtA)
	// Unsaved work in worktree a touches the line b changed; it is not compared.
	must(t, a.Write("notes.txt", lineEdited(11, "uncommitted in a")))
	beforeA, err := a.Snapshot(t.Context(), "notes.txt")
	must(t, err)

	rep, err := check(t, fixture.Open(wtB), "main", "feature/a", "feature/b")
	must(t, err)
	p := onlyPair(t, rep)
	equal(t, "merge", p.Merge, overlap.Clean)
	equal(t, "overlap", p.OverlapPaths, []string{"notes.txt"})

	afterA, err := a.Snapshot(t.Context(), "notes.txt")
	must(t, err)
	if d := beforeA.Diff(afterA); d != "" {
		t.Fatalf("worktree a changed:\n%s", d)
	}
	fromMain, err := check(t, r, "main", "feature/a", "feature/b")
	must(t, err)
	equal(t, "report from main checkout", fromMain, rep)
}

func TestDemoRepository(t *testing.T) {
	t.Parallel()
	r, err := fixture.Demo(t.Context(), filepath.Join(t.TempDir(), "demo"))
	must(t, err)
	rep, err := check(t, r, fixture.DemoBase, fixture.DemoBranches...)
	must(t, err)

	type row struct{ left, right, merge, overlap, conflicts string }
	var got []row
	for _, p := range rep.Pairs {
		got = append(got, row{p.Left, p.Right, p.Merge, strings.Join(p.OverlapPaths, ","), strings.Join(p.ConflictPaths, ",")})
	}
	equal(t, "pairs, in review order", got, []row{
		{"feature/billing", "feature/docs", "conflict", "README.md", "README.md"},
		{"feature/billing", "feature/login", "clean", "server/routes.go", ""},
		{"feature/docs", "feature/login", "clean", "", ""},
	})
	changed := map[string][]string{}
	for _, b := range rep.Branches {
		changed[b.Ref] = b.ChangedPaths
	}
	equal(t, "changed paths", changed, map[string][]string{
		"feature/billing": {"README.md", "server/checkout.go", "server/routes.go"},
		"feature/docs":    {"README.md", "docs/setup.md"},
		"feature/login":   {"server/login.go", "server/routes.go"},
	})
}

func TestReportIgnoresArgumentOrderAndRepeats(t *testing.T) {
	t.Parallel()
	r, err := fixture.Demo(t.Context(), filepath.Join(t.TempDir(), "demo"))
	must(t, err)
	first, err := check(t, r, "main", "feature/login", "feature/billing", "feature/docs")
	must(t, err)
	again, err := check(t, r, "main", "feature/docs", "feature/login", "feature/billing")
	must(t, err)
	equal(t, "report", again, first)
}

// The demo repository has the same commit IDs on every platform.
func TestDemoCommitIDsAreStable(t *testing.T) {
	t.Parallel()
	r, err := fixture.Demo(t.Context(), filepath.Join(t.TempDir(), "demo"))
	must(t, err)
	out, err := r.Git(t.Context(), "for-each-ref", "--format=%(refname) %(objectname:short=7)")
	must(t, err)
	want := strings.Join([]string{
		"refs/heads/feature/billing " + demoIDs["feature/billing"],
		"refs/heads/feature/docs " + demoIDs["feature/docs"],
		"refs/heads/feature/login " + demoIDs["feature/login"],
		"refs/heads/main " + demoIDs["main"],
	}, "\n") + "\n"
	equal(t, "demo refs", out, want)
}

// demoIDs are the abbreviated commit IDs of the demo branches. They change
// only when internal/fixture/demo.go changes.
var demoIDs = map[string]string{
	"main":            "3d10223",
	"feature/billing": "3104dcd",
	"feature/docs":    "f8e383c",
	"feature/login":   "3a4a08c",
}

// merge-tree prints conflicted paths relative to the current directory, so
// the check runs Git from the top of the working tree. Paths in the report
// are always relative to the repository root.
func TestPathsAreRepositoryRelativeFromASubdirectory(t *testing.T) {
	t.Parallel()
	r := newRepo(t, map[string]string{"web/app/main.txt": "a\nb\nc\n"})
	branch(t, r, "feature/a", edit("notes.txt", lineEdited(3, "a"), "a"), edit("web/app/main.txt", "a\nB from a\nc\n", "a2"))
	branch(t, r, "feature/b", edit("notes.txt", lineEdited(3, "b"), "b"), edit("web/app/main.txt", "a\nB from b\nc\n", "b2"))
	fromRoot, err := check(t, r, "main", "feature/a", "feature/b")
	must(t, err)
	want := []string{"notes.txt", "web/app/main.txt"}
	equal(t, "conflict paths from the root", onlyPair(t, fromRoot).ConflictPaths, want)

	sub := fixture.Open(filepath.Join(r.Dir, "web", "app")).Runner()
	fromSub, err := checkWith(t, r, sub, "main", "feature/a", "feature/b")
	must(t, err)
	equal(t, "report from web/app", fromSub, fromRoot)
}

func TestBareRepository(t *testing.T) {
	t.Parallel()
	r, err := fixture.Demo(t.Context(), filepath.Join(t.TempDir(), "demo"))
	must(t, err)
	bare := filepath.Join(t.TempDir(), "demo.git")
	_, err = r.Git(t.Context(), "clone", "--quiet", "--bare", r.Dir, bare)
	must(t, err)
	fromBare, err := overlap.Check(t.Context(), fixture.Open(bare).Runner(),
		overlap.Request{Base: fixture.DemoBase, Branches: fixture.DemoBranches})
	must(t, err)
	fromClone, err := check(t, r, fixture.DemoBase, fixture.DemoBranches...)
	must(t, err)
	equal(t, "report from the bare clone", fromBare, fromClone)
}

// Documents a limitation rather than a feature: each pair below merges
// cleanly, but once feature/a and feature/b are merged, lib/ has moved to
// pkg/ as a whole and feature/c's new lib/c.txt conflicts. The check is
// pairwise and does not try integration orders.
func TestPairwiseCleanCanStillConflictInSequence(t *testing.T) {
	t.Parallel()
	r := newRepo(t, map[string]string{"lib/a.txt": "a\n", "lib/b.txt": "b\n"})
	branch(t, r, "feature/a", fixture.Step{Msg: "move a", Move: [][2]string{{"lib/a.txt", "pkg/a.txt"}}})
	branch(t, r, "feature/b", fixture.Step{Msg: "move b", Move: [][2]string{{"lib/b.txt", "pkg/b.txt"}}})
	branch(t, r, "feature/c", edit("lib/c.txt", "c\n", "add c"))

	rep, err := check(t, r, "main", "feature/a", "feature/b", "feature/c")
	must(t, err)
	if rep.Conflicting() != 0 {
		t.Fatalf("want every pair clean, got %d conflicting", rep.Conflicting())
	}

	must(t, r.Branch(t.Context(), "integration", "feature/a"))
	_, err = r.Git(t.Context(), "merge", "--quiet", "--no-edit", "feature/b")
	must(t, err)
	must(t, r.Switch(t.Context(), "main"))
	rep, err = check(t, r, "main", "integration", "feature/c")
	must(t, err)
	p := onlyPair(t, rep)
	equal(t, "merge after integrating a and b", p.Merge, overlap.Conflict)
	equal(t, "conflict paths", p.ConflictPaths, []string{"pkg/c.txt"})
}
