package fixture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Open returns a Repo for an existing repository or linked worktree.
func Open(dir string) *Repo {
	return &Repo{Dir: dir, env: Env(), clock: Epoch}
}

// State is what branch-overlap promises to leave unchanged in a repository:
// every ref and HEAD, the index file byte for byte, the status of the
// working tree, the content of selected files, the list of worktrees and the
// absence of merge state files.
type State struct {
	Refs      string
	Head      string
	IndexHash string
	Status    string
	Worktrees string
	Files     map[string]string
	GitFiles  map[string]bool
}

// Snapshot records the repository's State. files are working-tree paths
// whose content is recorded as well (missing files are recorded as such).
func (r *Repo) Snapshot(ctx context.Context, files ...string) (State, error) {
	var s State
	var err error
	// Hash the index before running anything else in this snapshot.
	indexPath, err := r.gitPath(ctx, "index")
	if err != nil {
		return s, err
	}
	if b, err := os.ReadFile(indexPath); err == nil {
		sum := sha256.Sum256(b)
		s.IndexHash = hex.EncodeToString(sum[:])
	} else if !os.IsNotExist(err) {
		return s, err
	}
	if s.Refs, err = r.Git(ctx, "for-each-ref", "--format=%(refname) %(objectname)"); err != nil {
		return s, err
	}
	head, err := r.Git(ctx, "rev-parse", "--symbolic-full-name", "HEAD")
	if err != nil {
		return s, err
	}
	oid, err := r.Git(ctx, "rev-parse", "HEAD")
	if err != nil {
		return s, err
	}
	s.Head = strings.TrimSpace(head) + " " + strings.TrimSpace(oid)
	if s.Status, err = r.Git(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all"); err != nil {
		return s, err
	}
	if s.Worktrees, err = r.Git(ctx, "worktree", "list", "--porcelain"); err != nil {
		return s, err
	}
	s.Files = map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(r.Dir, filepath.FromSlash(f)))
		switch {
		case err == nil:
			s.Files[f] = string(b)
		case os.IsNotExist(err):
			s.Files[f] = "<missing>"
		default:
			return s, err
		}
	}
	s.GitFiles = map[string]bool{}
	for _, name := range []string{"MERGE_HEAD", "AUTO_MERGE", "ORIG_HEAD", "MERGE_MSG", "index.lock"} {
		p, err := r.gitPath(ctx, name)
		if err != nil {
			return s, err
		}
		_, statErr := os.Stat(p)
		s.GitFiles[name] = statErr == nil
	}
	return s, nil
}

// Diff describes how two states differ, or returns "" when they are equal.
func (s State) Diff(after State) string {
	var out []string
	cmp := func(name, a, b string) {
		if a != b {
			out = append(out, fmt.Sprintf("%s changed:\n--- before\n%s\n--- after\n%s", name, a, b))
		}
	}
	cmp("refs", s.Refs, after.Refs)
	cmp("HEAD", s.Head, after.Head)
	cmp("index", s.IndexHash, after.IndexHash)
	cmp("status", s.Status, after.Status)
	cmp("worktrees", s.Worktrees, after.Worktrees)
	for f, before := range s.Files {
		cmp("file "+f, before, after.Files[f])
	}
	for f, before := range s.GitFiles {
		if before != after.GitFiles[f] {
			out = append(out, fmt.Sprintf("%s existed before: %v, after: %v", f, before, after.GitFiles[f]))
		}
	}
	return strings.Join(out, "\n")
}

func (r *Repo) gitPath(ctx context.Context, name string) (string, error) {
	out, err := r.Git(ctx, "rev-parse", "--git-path", name)
	if err != nil {
		return "", err
	}
	p := strings.TrimSpace(out)
	if !filepath.IsAbs(p) {
		p = filepath.Join(r.Dir, p)
	}
	return p, nil
}
