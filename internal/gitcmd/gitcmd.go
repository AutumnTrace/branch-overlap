// Package gitcmd runs the installed git executable. A non-zero exit status is
// returned as data in Result, so callers can tell "git answered 1" (for
// example, a merge with conflicts) apart from "git could not be run at all".
package gitcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Result is what one git invocation produced.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// Runner invokes git in one repository.
type Runner struct {
	// Path is the git executable. Empty means "git" looked up on PATH.
	Path string
	// Dir is passed to git as -C. Empty means the current directory.
	Dir string
	// Env is the complete environment for git. Nil inherits the process
	// environment.
	Env []string
}

// Run executes git with args. The error is non-nil only when git could not be
// started, was killed, or the context ended; any exit status git itself
// returns is reported in Result.ExitCode.
func (r *Runner) Run(ctx context.Context, args ...string) (Result, error) {
	path := r.Path
	if path == "" {
		path = "git"
	}
	full := args
	if r.Dir != "" {
		full = append([]string{"-C", r.Dir}, args...)
	}
	cmd := exec.CommandContext(ctx, path, full...)
	env := r.Env
	if env == nil {
		env = os.Environ()
	}
	// Read-only commands must not refresh the index as a side effect.
	cmd.Env = append(env[:len(env):len(env)], "GIT_OPTIONAL_LOCKS=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	res := Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	if err == nil {
		return res, nil
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		res.ExitCode = exit.ExitCode()
		return res, nil
	}
	return res, fmt.Errorf("run %s: %w", path, err)
}

// Error describes a git invocation that exited with an unexpected status.
type Error struct {
	Args     []string
	ExitCode int
	Stderr   string
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("git %s exited with status %d", strings.Join(e.Args, " "), e.ExitCode)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

// Unexpected builds an *Error for res, trimming git's stderr to its first
// meaningful lines.
func Unexpected(args []string, res Result) *Error {
	return &Error{Args: args, ExitCode: res.ExitCode, Stderr: FirstLines(res.Stderr, 3)}
}

// FirstLines returns up to n non-empty lines of b, joined with "; ".
func FirstLines(b []byte, n int) string {
	var out []string
	for line := range strings.SplitSeq(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
		if len(out) == n {
			break
		}
	}
	return strings.Join(out, "; ")
}

// Version is a parsed `git version` line.
type Version struct {
	Major, Minor, Patch int
	// Raw is everything after "git version ", for example
	// "2.55.0.windows.5" or "2.39.5 (Apple Git-154)".
	Raw string
}

// AtLeast reports whether v is major.minor or newer.
func (v Version) AtLeast(major, minor int) bool {
	if v.Major != major {
		return v.Major > major
	}
	return v.Minor >= minor
}

// ParseVersion reads the output of `git version`.
func ParseVersion(out string) (Version, error) {
	line := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
	raw, ok := strings.CutPrefix(line, "git version ")
	if !ok || raw == "" {
		return Version{}, fmt.Errorf("unrecognised `git version` output %q", line)
	}
	v := Version{Raw: raw}
	numbers := strings.SplitN(strings.Fields(raw)[0], ".", 4)
	if len(numbers) < 2 {
		return Version{}, fmt.Errorf("unrecognised git version %q", raw)
	}
	parts := []*int{&v.Major, &v.Minor, &v.Patch}
	for i := 0; i < len(numbers) && i < len(parts); i++ {
		digits := numbers[i]
		if end := strings.IndexFunc(digits, func(r rune) bool { return r < '0' || r > '9' }); end >= 0 {
			digits = digits[:end]
		}
		n, err := strconv.Atoi(digits)
		if err != nil {
			if i < 2 {
				return Version{}, fmt.Errorf("unrecognised git version %q", raw)
			}
			break
		}
		*parts[i] = n
	}
	return v, nil
}
