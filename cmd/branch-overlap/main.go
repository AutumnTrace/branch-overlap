// Command branch-overlap reports which pairs of local branches change the same
// paths and which pairs Git would fail to merge without a textual conflict.
package main

import (
	"context"
	"os"
	"os/signal"
	"runtime/debug"

	"github.com/AutumnTrace/branch-overlap/internal/cli"
)

// version is set at release time with -ldflags "-X main.version=0.1.0".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, os.Args[1:], cli.Options{
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
		Version: resolveVersion(),
	})
	stop()
	os.Exit(code)
}

// resolveVersion prefers the release version, then the module version
// recorded by `go install ...@vX.Y.Z`, then the VCS revision of a local build.
func resolveVersion() string {
	if version != "dev" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return version
	}
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	var rev, modified string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value
		}
	}
	if len(rev) >= 7 {
		v := "dev (" + rev[:7]
		if modified == "true" {
			v += ", modified"
		}
		return v + ")"
	}
	return version
}
