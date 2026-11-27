package fixture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The untouched-repository assertions in the other packages are only as good
// as Snapshot; this shows it notices each kind of change it claims to cover.
func TestSnapshotNoticesChanges(t *testing.T) {
	t.Parallel()
	changes := map[string]func(t *testing.T, r *Repo){
		"ref moved": func(t *testing.T, r *Repo) {
			git(t, r, "update-ref", "refs/heads/feature/docs", "main")
		},
		"ref added": func(t *testing.T, r *Repo) {
			git(t, r, "branch", "extra", "main")
		},
		"HEAD switched": func(t *testing.T, r *Repo) {
			git(t, r, "switch", "--quiet", "feature/docs")
		},
		"index changed": func(t *testing.T, r *Repo) {
			if err := r.Write("README.md", "staged\n"); err != nil {
				t.Fatal(err)
			}
			git(t, r, "add", "README.md")
		},
		"working tree edited": func(t *testing.T, r *Repo) {
			if err := r.Write("server/main.go", "edited\n"); err != nil {
				t.Fatal(err)
			}
		},
		"merge state left behind": func(t *testing.T, r *Repo) {
			if err := os.WriteFile(filepath.Join(r.Dir, ".git", "MERGE_HEAD"), []byte("x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, err := Demo(t.Context(), filepath.Join(t.TempDir(), "demo"))
			if err != nil {
				t.Fatal(err)
			}
			before, err := r.Snapshot(t.Context(), "server/main.go")
			if err != nil {
				t.Fatal(err)
			}
			if again, err := r.Snapshot(t.Context(), "server/main.go"); err != nil || before.Diff(again) != "" {
				t.Fatalf("two snapshots of an unchanged repository differ: %v %s", err, before.Diff(again))
			}
			change(t, r)
			after, err := r.Snapshot(t.Context(), "server/main.go")
			if err != nil {
				t.Fatal(err)
			}
			if before.Diff(after) == "" {
				t.Errorf("Snapshot missed the change")
			}
		})
	}
}

func TestInitRefusesANonEmptyDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Demo(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("want a not-empty error, got %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "keep.txt")); string(b) != "mine\n" {
		t.Errorf("existing file was changed")
	}
}

func git(t *testing.T, r *Repo, args ...string) {
	t.Helper()
	if _, err := r.Git(t.Context(), args...); err != nil {
		t.Fatal(err)
	}
}
