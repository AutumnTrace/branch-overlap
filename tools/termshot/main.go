// Command termshot regenerates the README screenshot from a real run: it
// builds branch-overlap, creates the demo repository, runs the headline
// command, and writes its exact output into an HTML terminal frame. With
// -chrome it also renders that page to a PNG with headless Chrome/Chromium.
//
//	go run ./tools/termshot -html docs/media/check.html -png docs/media/check.png -chrome "<path to chrome>"
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

var headline = []string{"check", "main", "feature/login", "feature/billing", "feature/docs"}

func main() {
	htmlOut := flag.String("html", "check.html", "HTML file to write")
	pngOut := flag.String("png", "", "PNG file to render (needs -chrome)")
	chrome := flag.String("chrome", "", "Chrome or Chromium executable for -png")
	flag.Parse()
	if err := run(*htmlOut, *pngOut, *chrome); err != nil {
		fmt.Fprintln(os.Stderr, "termshot:", err)
		os.Exit(1)
	}
}

func run(htmlOut, pngOut, chrome string) error {
	work, err := os.MkdirTemp("", "branch-overlap-termshot-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	bin := filepath.Join(work, "branch-overlap"+exeSuffix())
	build := exec.Command("go", "build", "-o", bin, "./cmd/branch-overlap")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("build: %w", err)
	}
	demo := filepath.Join(work, "demo")
	if out, err := exec.Command(bin, "demo-repo", demo).CombinedOutput(); err != nil {
		return fmt.Errorf("demo-repo: %v\n%s", err, out)
	}
	cmd := exec.Command(bin, headline...)
	cmd.Dir = demo
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	code := 0
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return err
		}
		code = exit.ExitCode()
	}
	if stderr.Len() > 0 {
		return fmt.Errorf("unexpected stderr:\n%s", stderr.String())
	}

	lines := []string{"$ branch-overlap " + strings.Join(headline, " ")}
	lines = append(lines, strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")...)
	lines = append(lines, "$ echo $?", fmt.Sprint(code))
	page, cols := render(lines)
	if err := os.WriteFile(htmlOut, []byte(page), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s: %d lines, %d columns, exit status %d\n", htmlOut, len(lines), cols, code)

	if pngOut == "" {
		return nil
	}
	if chrome == "" {
		return errors.New("-png needs -chrome")
	}
	abs, err := filepath.Abs(htmlOut)
	if err != nil {
		return err
	}
	pngAbs, err := filepath.Abs(pngOut)
	if err != nil {
		return err
	}
	// About 7.75 px per column at 14 px Cascadia Mono or Consolas, 21 px per line, plus padding.
	width := int(float64(cols)*7.75) + 2*40 + 2*24
	height := len(lines)*21 + 2*40 + 2*20 + 32
	shot := exec.Command(chrome, "--headless", "--disable-gpu", "--hide-scrollbars",
		"--force-device-scale-factor=2", fmt.Sprintf("--window-size=%d,%d", width, height),
		"--screenshot="+pngAbs, "file:///"+filepath.ToSlash(abs))
	if out, err := shot.CombinedOutput(); err != nil {
		return fmt.Errorf("chrome: %v\n%s", err, out)
	}
	fmt.Printf("wrote %s (%dx%d CSS px at 2x)\n", pngOut, width, height)
	return nil
}

func render(lines []string) (string, int) {
	cols := 0
	var body strings.Builder
	for _, l := range lines {
		cols = max(cols, utf8.RuneCountInString(l))
		esc := html.EscapeString(l)
		switch {
		case strings.HasPrefix(l, "$ "):
			esc = `<span class="prompt">$</span> <span class="cmd">` + html.EscapeString(l[2:]) + `</span>`
		case strings.Contains(l, " conflict "):
			esc = strings.Replace(esc, " conflict ", ` <span class="bad">conflict</span> `, 1)
		}
		body.WriteString(esc + "\n")
	}
	page := `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>branch-overlap check</title>
<style>
  html, body { margin: 0; background: #e8e6e1; }
  .frame { margin: 40px; border-radius: 10px; overflow: hidden; background: #1d1f21;
           box-shadow: 0 6px 24px rgba(0,0,0,.25); display: inline-block; }
  .bar { height: 32px; background: #2c2e31; padding-left: 14px; display: flex; gap: 8px; align-items: center; }
  .bar i { width: 11px; height: 11px; border-radius: 50%; background: #55585c; }
  pre { margin: 0; padding: 20px 24px; color: #d6d6d2; font: 14px/21px "Cascadia Mono", Consolas, "DejaVu Sans Mono", monospace; }
  .prompt { color: #8fbf7f; }
  .cmd { color: #ffffff; }
  .bad { color: #f07c6c; }
</style>
</head>
<body><div class="frame"><div class="bar"><i></i><i></i><i></i></div><pre>` + body.String() + `</pre></div></body>
</html>
`
	return page, cols
}

func exeSuffix() string {
	if os.PathSeparator == '\\' {
		return ".exe"
	}
	return ""
}
