// Package overlap compares local branch tips that share a base: which paths
// each pair of branches both changed, and whether Git would merge the pair
// without a textual conflict.
//
// Every Git command it runs is read-only with respect to refs, the index and
// the working tree. `git merge-tree --write-tree` does write the merged tree
// (and any blobs with conflict markers) to the object database; those objects
// are unreachable and are removed by a later `git gc`.
package overlap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/AutumnTrace/branch-overlap/internal/gitcmd"
)

// MinGitMajor and MinGitMinor name the oldest Git with the two-commit
// `merge-tree --write-tree` mode and its -z and --name-only options (2.38).
const (
	MinGitMajor = 2
	MinGitMinor = 38
)

// Scope is stated in every report so nobody mistakes a clean result for a
// statement about uncommitted work.
const Scope = "committed branch tips only; uncommitted changes in any worktree are not compared"

// Merge outcomes.
const (
	Clean    = "clean"
	Conflict = "conflict"
)

// Git runs one git command. *gitcmd.Runner implements it; tests substitute
// fakes to simulate failures.
type Git interface {
	Run(ctx context.Context, args ...string) (gitcmd.Result, error)
}

// Request names the base and the local branches to compare.
type Request struct {
	Base     string
	Branches []string
}

// Commit is a resolved revision.
type Commit struct {
	Ref    string `json:"ref"`
	Commit string `json:"commit"`
	Short  string `json:"short"`
}

// Branch is a resolved branch tip and the paths it changed since the base.
type Branch struct {
	Commit
	ChangedPaths []string `json:"changed_paths"`
}

// ConflictDetail is one CONFLICT message from merge-tree.
type ConflictDetail struct {
	// Type is Git's conflict type, for example "CONFLICT (contents)".
	Type  string   `json:"type"`
	Paths []string `json:"paths"`
}

// Pair is the result for two branches.
type Pair struct {
	Left  string `json:"left"`
	Right string `json:"right"`
	// Merge is Clean or Conflict.
	Merge string `json:"merge"`
	// OverlapPaths were changed (added, modified or deleted) by both branches.
	OverlapPaths []string `json:"overlap_paths"`
	// ConflictPaths are the paths left conflicted in the simulated merge.
	// They can lie outside OverlapPaths, for example after a rename.
	ConflictPaths []string         `json:"conflict_paths"`
	Conflicts     []ConflictDetail `json:"conflicts"`
	// MergedTree is the tree merge-tree wrote; inspect it with git ls-tree.
	MergedTree string `json:"merged_tree"`
}

// Report is the outcome of a completed check.
type Report struct {
	GitVersion string
	Base       Commit
	Branches   []Branch
	Pairs      []Pair
}

// Conflicting returns the number of pairs whose merge would conflict.
func (r *Report) Conflicting() int {
	n := 0
	for _, p := range r.Pairs {
		if p.Merge == Conflict {
			n++
		}
	}
	return n
}

// InputError reports a problem with what the user asked for, as opposed to a
// failure while running Git.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputErrorf(format string, args ...any) error {
	return &InputError{Msg: fmt.Sprintf(format, args...)}
}

// IsInputError reports whether err is an *InputError.
func IsInputError(err error) bool {
	var ie *InputError
	return errors.As(err, &ie)
}

// Check compares every pair of req.Branches.
func Check(ctx context.Context, git Git, req Request) (*Report, error) {
	names, err := validate(req)
	if err != nil {
		return nil, err
	}
	version, err := probeVersion(ctx, git)
	if err != nil {
		return nil, err
	}
	cdup, err := ensureRepository(ctx, git)
	if err != nil {
		return nil, err
	}
	if cdup != "" {
		// merge-tree prints conflicted paths relative to the current
		// directory; run everything from the top of the working tree.
		git = atTopLevel{git: git, cdup: cdup}
	}

	base, tips, err := resolve(ctx, git, req.Base, names)
	if err != nil {
		return nil, err
	}
	if err := abbreviate(ctx, git, append([]*Commit{&base}, commitsOf(tips)...)); err != nil {
		return nil, err
	}
	if err := probeMergeTree(ctx, git, version, base.Commit); err != nil {
		return nil, err
	}
	for i := range tips {
		if err := ensureAncestor(ctx, git, base, tips[i].Commit); err != nil {
			return nil, err
		}
		paths, err := changedPaths(ctx, git, base.Commit, tips[i].Commit.Commit)
		if err != nil {
			return nil, err
		}
		tips[i].ChangedPaths = paths
	}

	var pairs []Pair
	for i := range tips {
		for j := i + 1; j < len(tips); j++ {
			p, err := comparePair(ctx, git, tips[i], tips[j])
			if err != nil {
				return nil, err
			}
			pairs = append(pairs, p)
		}
	}
	sortPairs(pairs)
	return &Report{GitVersion: version.Raw, Base: base, Branches: tips, Pairs: pairs}, nil
}

// validate checks the request without running Git and returns the branch
// names sorted, so the order on the command line does not change the report.
func validate(req Request) ([]string, error) {
	if strings.TrimSpace(req.Base) == "" {
		return nil, inputErrorf("the base revision is empty")
	}
	if len(req.Branches) < 2 {
		return nil, inputErrorf("need at least two branches to compare, got %d", len(req.Branches))
	}
	seen := make(map[string]bool, len(req.Branches))
	names := make([]string, 0, len(req.Branches))
	for _, b := range req.Branches {
		name := strings.TrimPrefix(b, "refs/heads/")
		if name == "" {
			return nil, inputErrorf("empty branch name")
		}
		if seen[name] {
			return nil, inputErrorf("branch %s is listed twice", name)
		}
		seen[name] = true
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

func probeVersion(ctx context.Context, git Git) (gitcmd.Version, error) {
	args := []string{"version"}
	res, err := git.Run(ctx, args...)
	if err != nil {
		return gitcmd.Version{}, fmt.Errorf("cannot run git: %w", err)
	}
	if res.ExitCode != 0 {
		return gitcmd.Version{}, gitcmd.Unexpected(args, res)
	}
	v, err := gitcmd.ParseVersion(string(res.Stdout))
	if err != nil {
		return gitcmd.Version{}, err
	}
	if !v.AtLeast(MinGitMajor, MinGitMinor) {
		return gitcmd.Version{}, fmt.Errorf("git %s is too old: branch-overlap needs Git %d.%d or newer for `merge-tree --write-tree`",
			v.Raw, MinGitMajor, MinGitMinor)
	}
	return v, nil
}

// ensureRepository fails unless git runs inside a repository, and returns the
// path from the current directory to the top of the working tree ("" at the
// top, in a bare repository or inside the .git directory).
func ensureRepository(ctx context.Context, git Git) (string, error) {
	res, err := git.Run(ctx, "rev-parse", "--show-cdup")
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", inputErrorf("not a Git repository: %s", gitcmd.FirstLines(res.Stderr, 1))
	}
	return strings.TrimRight(string(res.Stdout), "\r\n"), nil
}

// atTopLevel runs every command with -C <cdup>. Git applies successive -C
// options relative to each other, so this composes with gitcmd.Runner.Dir.
type atTopLevel struct {
	git  Git
	cdup string
}

func (a atTopLevel) Run(ctx context.Context, args ...string) (gitcmd.Result, error) {
	return a.git.Run(ctx, append([]string{"-C", a.cdup}, args...)...)
}

// resolve reads every branch tip with one for-each-ref call, so each name is
// resolved exactly once and the rest of the check works on commit IDs. The
// base may be a local branch or any revision that names a commit.
func resolve(ctx context.Context, git Git, base string, names []string) (Commit, []Branch, error) {
	args := []string{"for-each-ref", "--format=%(objectname) %(objecttype) %(refname)", "--"}
	for _, n := range names {
		args = append(args, "refs/heads/"+n)
	}
	baseBranch := strings.TrimPrefix(base, "refs/heads/")
	args = append(args, "refs/heads/"+baseBranch)
	res, err := git.Run(ctx, args...)
	if err != nil {
		return Commit{}, nil, err
	}
	if res.ExitCode != 0 {
		return Commit{}, nil, gitcmd.Unexpected(args[:2], res)
	}
	heads := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimRight(string(res.Stdout), "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.SplitN(line, " ", 3)
		if len(f) != 3 || !isObjectID(f[0]) {
			return Commit{}, nil, fmt.Errorf("unexpected for-each-ref line %q", line)
		}
		if f[1] == "commit" {
			heads[f[2]] = f[0]
		}
	}

	tips := make([]Branch, len(names))
	for i, n := range names {
		oid, ok := heads["refs/heads/"+n]
		if !ok {
			return Commit{}, nil, inputErrorf("%s is not a local branch (refs/heads/%s does not exist)", n, n)
		}
		tips[i] = Branch{Commit: Commit{Ref: n, Commit: oid}}
	}

	if oid, ok := heads["refs/heads/"+baseBranch]; ok {
		return Commit{Ref: base, Commit: oid}, tips, nil
	}
	revArgs := []string{"rev-parse", "--verify", "--quiet", "--end-of-options", base + "^{commit}"}
	res, err = git.Run(ctx, revArgs...)
	if err != nil {
		return Commit{}, nil, err
	}
	oid := strings.TrimSpace(string(res.Stdout))
	switch {
	case res.ExitCode == 0 && isObjectID(oid):
		return Commit{Ref: base, Commit: oid}, tips, nil
	case res.ExitCode == 1 || res.ExitCode == 128:
		return Commit{}, nil, inputErrorf("base %s does not name a commit", base)
	default:
		return Commit{}, nil, gitcmd.Unexpected(revArgs[:3], res)
	}
}

func commitsOf(tips []Branch) []*Commit {
	out := make([]*Commit, len(tips))
	for i := range tips {
		out[i] = &tips[i].Commit
	}
	return out
}

// abbreviate fills in Short for each commit with one rev-list call. Git picks
// the length, so abbreviations stay unique in large repositories.
func abbreviate(ctx context.Context, git Git, commits []*Commit) error {
	args := []string{"rev-list", "--no-walk=unsorted", "--no-commit-header", "--format=%H %h"}
	for _, c := range commits {
		args = append(args, c.Commit)
	}
	res, err := git.Run(ctx, args...)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return gitcmd.Unexpected(args[:4], res)
	}
	short := map[string]string{}
	for line := range strings.SplitSeq(string(res.Stdout), "\n") {
		if full, abbrev, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			short[full] = abbrev
		}
	}
	for _, c := range commits {
		s, ok := short[c.Commit]
		if !ok {
			return fmt.Errorf("git rev-list did not abbreviate %s", c.Commit)
		}
		c.Short = s
	}
	return nil
}

// probeMergeTree runs a trivial merge of the base with itself using the exact
// options the check relies on, so a Git that reports a new enough version but
// lacks them fails here with one clear message instead of mid-check.
func probeMergeTree(ctx context.Context, git Git, v gitcmd.Version, base string) error {
	args := []string{"merge-tree", "--write-tree", "-z", "--name-only", base, base}
	res, err := git.Run(ctx, args...)
	if err != nil {
		return err
	}
	if res.ExitCode == 0 {
		if _, perr := parseMergeTree(res.Stdout, false); perr == nil {
			return nil
		}
	}
	return fmt.Errorf("git %s cannot run `git merge-tree --write-tree -z --name-only` (status %d): %s",
		v.Raw, res.ExitCode, gitcmd.FirstLines(res.Stderr, 2))
}

func ensureAncestor(ctx context.Context, git Git, base Commit, tip Commit) error {
	args := []string{"merge-base", "--is-ancestor", base.Commit, tip.Commit}
	res, err := git.Run(ctx, args...)
	if err != nil {
		return err
	}
	switch res.ExitCode {
	case 0:
		return nil
	case 1:
		return inputErrorf("base %s (%s) is not an ancestor of %s (%s); every branch must contain the base",
			base.Ref, base.Short, tip.Ref, tip.Short)
	default:
		return gitcmd.Unexpected(args[:2], res)
	}
}

// changedPaths lists the paths that differ between base and tip, as raw
// NUL-delimited names. Rename detection is off, so a rename contributes both
// its old and its new path.
func changedPaths(ctx context.Context, git Git, base, tip string) ([]string, error) {
	args := []string{"diff-tree", "-r", "-z", "--name-only", "--no-renames", base, tip}
	res, err := git.Run(ctx, args...)
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, gitcmd.Unexpected(args[:5], res)
	}
	paths := splitNUL(res.Stdout)
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

func comparePair(ctx context.Context, git Git, a, b Branch) (Pair, error) {
	p := Pair{
		Left:          a.Ref,
		Right:         b.Ref,
		OverlapPaths:  intersect(a.ChangedPaths, b.ChangedPaths),
		ConflictPaths: []string{},
		Conflicts:     []ConflictDetail{},
	}
	args := []string{"merge-tree", "--write-tree", "-z", "--name-only", a.Commit.Commit, b.Commit.Commit}
	res, err := git.Run(ctx, args...)
	if err != nil {
		return Pair{}, err
	}
	switch res.ExitCode {
	case 0:
		p.Merge = Clean
	case 1:
		p.Merge = Conflict
	default:
		// Not a conflict: Git could not perform the simulation at all.
		return Pair{}, fmt.Errorf("simulating the merge of %s and %s failed: %w", a.Ref, b.Ref, gitcmd.Unexpected(args[:4], res))
	}
	out, err := parseMergeTree(res.Stdout, p.Merge == Conflict)
	if err != nil {
		return Pair{}, fmt.Errorf("simulating the merge of %s and %s: %w", a.Ref, b.Ref, err)
	}
	p.MergedTree = out.Tree
	p.ConflictPaths = append(p.ConflictPaths, out.Conflicted...)
	slices.Sort(p.ConflictPaths)
	p.ConflictPaths = slices.Compact(p.ConflictPaths)
	for _, m := range out.Messages {
		if strings.HasPrefix(m.Type, "CONFLICT") {
			p.Conflicts = append(p.Conflicts, ConflictDetail{Type: m.Type, Paths: m.Paths})
		}
	}
	slices.SortFunc(p.Conflicts, func(x, y ConflictDetail) int {
		if c := slices.Compare(x.Paths, y.Paths); c != 0 {
			return c
		}
		return strings.Compare(x.Type, y.Type)
	})
	return p, nil
}

// sortPairs orders pairs by what to review first: conflicting pairs, then
// pairs that share paths but merge cleanly, then disjoint pairs. Within a
// group, more affected paths come first, then branch names.
func sortPairs(pairs []Pair) {
	rank := func(p Pair) (int, int) {
		switch {
		case p.Merge == Conflict:
			return 0, len(p.ConflictPaths)
		case len(p.OverlapPaths) > 0:
			return 1, len(p.OverlapPaths)
		default:
			return 2, 0
		}
	}
	slices.SortStableFunc(pairs, func(x, y Pair) int {
		gx, nx := rank(x)
		gy, ny := rank(y)
		if gx != gy {
			return gx - gy
		}
		if nx != ny {
			return ny - nx
		}
		if c := strings.Compare(x.Left, y.Left); c != 0 {
			return c
		}
		return strings.Compare(x.Right, y.Right)
	})
}

func splitNUL(b []byte) []string {
	out := []string{}
	for f := range bytes.SplitSeq(b, []byte{0}) {
		if len(f) > 0 {
			out = append(out, string(f))
		}
	}
	return out
}

// intersect returns the paths present in both sorted slices.
func intersect(a, b []string) []string {
	out := []string{}
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch c := strings.Compare(a[i], b[j]); {
		case c == 0:
			out = append(out, a[i])
			i++
			j++
		case c < 0:
			i++
		default:
			j++
		}
	}
	return out
}
