package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/AutumnTrace/branch-overlap/internal/fixture"
	"github.com/AutumnTrace/branch-overlap/internal/report"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

type result struct {
	stdout, stderr string
	code           int
}

func run(t *testing.T, args ...string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), args, Options{
		Stdout:  &stdout,
		Stderr:  &stderr,
		Version: "test",
		GitEnv:  fixture.Env(),
	})
	return result{stdout.String(), stderr.String(), code}
}

func demoDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo")
	if res := run(t, "demo-repo", dir); res.code != ExitOK {
		t.Fatalf("demo-repo exited %d: %s", res.code, res.stderr)
	}
	return dir
}

func headline(dir string, extra ...string) []string {
	args := append([]string{"check", "--repo", dir}, extra...)
	return append(append(args, fixture.DemoBase), fixture.DemoBranches...)
}

// normalizeJSON hides the one field that depends on the machine.
func normalizeJSON(s string) string {
	return regexp.MustCompile(`"git_version": "[^"]*"`).ReplaceAllString(s, `"git_version": "GIT"`)
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("output differs from %s (run go test ./internal/cli -update to accept):\n--- got\n%s\n--- want\n%s", path, got, want)
	}
}

func TestHeadlineTable(t *testing.T) {
	t.Parallel()
	res := run(t, headline(demoDir(t))...)
	if res.code != ExitConflict || res.stderr != "" {
		t.Fatalf("exit %d, stderr %q", res.code, res.stderr)
	}
	golden(t, "demo-table.txt", res.stdout)
}

func TestHeadlineJSON(t *testing.T) {
	t.Parallel()
	res := run(t, headline(demoDir(t), "--json")...)
	if res.code != ExitConflict || res.stderr != "" {
		t.Fatalf("exit %d, stderr %q", res.code, res.stderr)
	}
	golden(t, "demo-report.json", normalizeJSON(res.stdout))

	var doc report.Document
	if err := json.Unmarshal([]byte(res.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 1 || doc.Tool.Version != "test" {
		t.Errorf("schema %d, tool %+v", doc.SchemaVersion, doc.Tool)
	}
	if want := (report.Summary{Pairs: 3, Conflicting: 1, SharedClean: 1, Disjoint: 1}); doc.Summary != want {
		t.Errorf("summary %+v, want %+v", doc.Summary, want)
	}
}

func TestExitStatus(t *testing.T) {
	t.Parallel()
	dir := demoDir(t)
	cases := []struct {
		name string
		args []string
		code int
		// stderrHas is a substring of stderr; "" means stderr must be empty.
		stderrHas string
	}{
		{"no conflict", []string{"check", "--repo", dir, "main", "feature/login", "feature/docs"}, ExitOK, ""},
		{"shared but clean", []string{"check", "--repo=" + dir, "main", "feature/login", "feature/billing"}, ExitOK, ""},
		{"conflict", []string{"check", "--repo", dir, "main", "feature/billing", "feature/docs"}, ExitConflict, ""},
		{"options after arguments", []string{"check", "main", "feature/billing", "feature/docs", "--json", "--repo", dir}, ExitConflict, ""},
		{"missing branch", []string{"check", "--repo", dir, "main", "feature/login", "feature/nope"}, ExitError, "feature/nope is not a local branch"},
		{"missing base", []string{"check", "--repo", dir, "trunk", "feature/login", "feature/docs"}, ExitError, "base trunk does not name a commit"},
		{"subdirectory of the repository", []string{"check", "--repo", filepath.Join(dir, "server"), "main", "feature/billing", "feature/docs"}, ExitConflict, ""},
		{"not a repository", []string{"check", "--repo", t.TempDir(), "main", "a", "b"}, ExitError, "not a Git repository"},
		{"one branch", []string{"check", "--repo", dir, "main", "feature/login"}, ExitError, "at least two branches"},
		{"unknown option", []string{"check", "--colour", "main", "a", "b"}, ExitError, `unknown option "--colour"`},
		{"repo without value", []string{"check", "main", "a", "b", "--repo"}, ExitError, "--repo needs a directory"},
		{"unknown command", []string{"compare"}, ExitError, `unknown command "compare"`},
		{"no arguments", nil, ExitError, "Usage:"},
		{"help", []string{"help"}, ExitOK, ""},
		{"check help", []string{"check", "--help"}, ExitOK, ""},
		{"version", []string{"--version"}, ExitOK, ""},
	}
	for _, tc := range cases {
		res := run(t, tc.args...)
		if res.code != tc.code {
			t.Errorf("%s: exit %d, want %d (stderr %q)", tc.name, res.code, tc.code, res.stderr)
		}
		if tc.stderrHas == "" && res.stderr != "" {
			t.Errorf("%s: unexpected stderr %q", tc.name, res.stderr)
		}
		if tc.stderrHas != "" && !strings.Contains(res.stderr, tc.stderrHas) {
			t.Errorf("%s: stderr %q lacks %q", tc.name, res.stderr, tc.stderrHas)
		}
		if tc.code == ExitError && res.stdout != "" {
			t.Errorf("%s: an error must not write to stdout, got %q", tc.name, res.stdout)
		}
	}
}

func TestVersion(t *testing.T) {
	t.Parallel()
	if res := run(t, "version"); res.stdout != "branch-overlap test\n" {
		t.Errorf("version printed %q", res.stdout)
	}
}

func TestDemoRepoRefusesExistingContent(t *testing.T) {
	t.Parallel()
	dir := demoDir(t)
	res := run(t, "demo-repo", dir)
	if res.code != ExitError || !strings.Contains(res.stderr, "not empty") {
		t.Fatalf("second demo-repo: exit %d, stderr %q", res.code, res.stderr)
	}
	if res := run(t, "demo-repo"); res.code != ExitError {
		t.Errorf("demo-repo without a directory exited %d", res.code)
	}
}

// The headline command as a user types it: inside the repository, no --repo.
func TestCheckInTheCurrentDirectory(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "demo-table.txt"))
	if err != nil {
		t.Fatal(err)
	}
	dir := demoDir(t)
	t.Chdir(filepath.Join(dir, "server"))
	res := run(t, append([]string{"check", fixture.DemoBase}, fixture.DemoBranches...)...)
	if res.code != ExitConflict {
		t.Fatalf("exit %d, stderr %q", res.code, res.stderr)
	}
	if res.stdout != string(want) {
		t.Errorf("output differs from testdata/demo-table.txt:\n%s", res.stdout)
	}
}
