// Package fixture builds real Git repositories with a known history: the
// demo repository behind `branch-overlap demo-repo`, and the scenarios the
// integration tests run against.
//
// Every git command it runs uses an isolated configuration (no system or
// global config, a fixed author and fixed commit times), so the same script
// produces the same commit IDs on Linux, macOS and Windows.
package fixture

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AutumnTrace/branch-overlap/internal/gitcmd"
)

// Epoch is the commit time of the first fixture commit (2026-11-27 09:00
// UTC). Each later commit is one minute after the previous one.
const Epoch int64 = 1795770000

// Env returns an environment for running git against fixture repositories:
// the process environment without any GIT_* variables, plus an empty
// system and global configuration and a fixed identity.
func Env() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Demo Author",
		"GIT_AUTHOR_EMAIL=demo@example.invalid",
		"GIT_COMMITTER_NAME=Demo Author",
		"GIT_COMMITTER_EMAIL=demo@example.invalid",
	)
}

// Repo is a fixture repository under construction.
type Repo struct {
	Dir   string
	env   []string
	clock int64
}

// Init creates an empty repository with branch main in dir, which must not
// exist or be empty.
func Init(ctx context.Context, dir string) (*Repo, error) {
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return nil, fmt.Errorf("%s is not empty", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	r := &Repo{Dir: dir, env: Env(), clock: Epoch}
	if _, err := r.Git(ctx, "init", "--quiet", "--initial-branch=main", "--object-format=sha1"); err != nil {
		return nil, err
	}
	// Byte-for-byte content on every platform, whatever Git for Windows' defaults are.
	if _, err := r.Git(ctx, "config", "core.autocrlf", "false"); err != nil {
		return nil, err
	}
	return r, nil
}

// Runner returns a runner for this repository with the fixture environment.
func (r *Repo) Runner() *gitcmd.Runner {
	return &gitcmd.Runner{Dir: r.Dir, Env: r.env}
}

// Git runs git in the repository and returns its stdout. Any non-zero exit
// status is an error.
func (r *Repo) Git(ctx context.Context, args ...string) (string, error) {
	res, err := r.Runner().Run(ctx, args...)
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", gitcmd.Unexpected(args, res)
	}
	return string(res.Stdout), nil
}

// Write creates or replaces a file, creating parent directories.
func (r *Repo) Write(rel, content string) error {
	path := filepath.Join(r.Dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// Commit stages everything and commits it with the next fixture timestamp.
func (r *Repo) Commit(ctx context.Context, message string) error {
	if _, err := r.Git(ctx, "add", "--all"); err != nil {
		return err
	}
	stamp := fmt.Sprintf("@%d +0000", r.clock)
	r.clock += 60
	saved := r.env
	r.env = append(saved[:len(saved):len(saved)], "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
	defer func() { r.env = saved }()
	_, err := r.Git(ctx, "commit", "--quiet", "--no-verify", "--message", message)
	return err
}

// Branch creates branch name at from and checks it out.
func (r *Repo) Branch(ctx context.Context, name, from string) error {
	_, err := r.Git(ctx, "switch", "--quiet", "--create", name, from)
	return err
}

// Switch checks out an existing branch.
func (r *Repo) Switch(ctx context.Context, name string) error {
	_, err := r.Git(ctx, "switch", "--quiet", name)
	return err
}

// Move renames a tracked path with git mv.
func (r *Repo) Move(ctx context.Context, from, to string) error {
	if dir := filepath.Dir(filepath.Join(r.Dir, filepath.FromSlash(to))); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	_, err := r.Git(ctx, "mv", "--", from, to)
	return err
}

// Step is one change in a scripted history.
type Step struct {
	Write map[string]string // path -> new content
	Move  [][2]string       // {from, to}, applied before Write
	Msg   string
}

// Apply performs steps in order, committing after each.
func (r *Repo) Apply(ctx context.Context, steps ...Step) error {
	for _, s := range steps {
		for _, mv := range s.Move {
			if err := r.Move(ctx, mv[0], mv[1]); err != nil {
				return err
			}
		}
		for _, path := range sortedKeys(s.Write) {
			if err := r.Write(path, s.Write[path]); err != nil {
				return err
			}
		}
		if err := r.Commit(ctx, s.Msg); err != nil {
			return err
		}
	}
	return nil
}

func sortedKeys(m map[string]string) []string {
	return slices.Sorted(maps.Keys(m))
}
