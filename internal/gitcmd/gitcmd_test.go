package gitcmd

import (
	"context"
	"testing"
)

func TestParseVersion(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in           string
		major, minor int
		raw          string
		atLeast238   bool
	}{
		{"git version 2.55.0.windows.5\n", 2, 55, "2.55.0.windows.5", true},
		{"git version 2.39.5 (Apple Git-154)\n", 2, 39, "2.39.5 (Apple Git-154)", true},
		{"git version 2.38.0", 2, 38, "2.38.0", true},
		{"git version 2.37.7", 2, 37, "2.37.7", false},
		{"git version 3.0.0-rc1", 3, 0, "3.0.0-rc1", true},
		{"git version 2.45.GIT", 2, 45, "2.45.GIT", true},
	}
	for _, tc := range cases {
		v, err := ParseVersion(tc.in)
		if err != nil {
			t.Errorf("%q: %v", tc.in, err)
			continue
		}
		if v.Major != tc.major || v.Minor != tc.minor || v.Raw != tc.raw || v.AtLeast(2, 38) != tc.atLeast238 {
			t.Errorf("%q: got %+v (AtLeast(2,38)=%v)", tc.in, v, v.AtLeast(2, 38))
		}
	}
	for _, bad := range []string{"", "hello", "git version ", "git version x.y"} {
		if v, err := ParseVersion(bad); err == nil {
			t.Errorf("%q: want an error, got %+v", bad, v)
		}
	}
}

func TestRunReportsExitStatusAsData(t *testing.T) {
	t.Parallel()
	r := &Runner{Dir: t.TempDir()}
	res, err := r.Run(context.Background(), "rev-parse", "--verify", "--quiet", "does-not-exist")
	if err != nil {
		t.Fatalf("a non-zero exit must not be an error: %v", err)
	}
	if res.ExitCode == 0 {
		t.Errorf("want a non-zero exit status outside a repository")
	}

	if _, err := (&Runner{Path: "no-such-git-binary-xyz"}).Run(context.Background(), "version"); err == nil {
		t.Errorf("want an error for a missing executable")
	}
}

func TestFirstLines(t *testing.T) {
	t.Parallel()
	got := FirstLines([]byte("\nfatal: one\r\n\nhint: two\nhint: three\nhint: four\n"), 3)
	if got != "fatal: one; hint: two; hint: three" {
		t.Errorf("FirstLines = %q", got)
	}
}
