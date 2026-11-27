// Command release builds the release assets for one version into an empty
// directory: an archive per platform, the example JSON report produced by the
// packaged native binary, and a SHA-256 checksum file. The tag workflow runs
// exactly this; run it locally to reproduce a release.
//
//	go run ./tools/release -version 0.1.0 -out dist
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const name = "branch-overlap"

var targets = []struct{ goos, goarch string }{
	{"darwin", "amd64"},
	{"darwin", "arm64"},
	{"linux", "amd64"},
	{"linux", "arm64"},
	{"windows", "amd64"},
	{"windows", "arm64"},
}

var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

func main() {
	version := flag.String("version", "", "version to stamp, without the leading v (for example 0.1.0)")
	out := flag.String("out", "dist", "output directory; must be missing or empty")
	flag.Parse()
	if err := run(*version, *out); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(version, out string) error {
	if !versionPattern.MatchString(version) {
		return fmt.Errorf("-version %q is not X.Y.Z[-suffix]", version)
	}
	if entries, err := os.ReadDir(out); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty", out)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	stamp, err := sourceTime()
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "branch-overlap-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	var native string
	for _, t := range targets {
		base := fmt.Sprintf("%s_%s_%s_%s", name, version, t.goos, t.goarch)
		exe := name
		if t.goos == "windows" {
			exe += ".exe"
		}
		bin := filepath.Join(work, base, exe)
		cmd := exec.Command("go", "build", "-trimpath",
			"-ldflags", "-s -w -X main.version="+version,
			"-o", bin, "./cmd/branch-overlap")
		cmd.Env = append(os.Environ(), "GOOS="+t.goos, "GOARCH="+t.goarch, "CGO_ENABLED=0")
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("build %s/%s: %w", t.goos, t.goarch, err)
		}
		files := []archiveFile{
			{name: base + "/" + exe, path: bin, mode: 0o755},
			{name: base + "/LICENSE", path: "LICENSE", mode: 0o644},
			{name: base + "/README.md", path: "README.md", mode: 0o644},
		}
		archive := filepath.Join(out, base+".tar.gz")
		write := writeTarGz
		if t.goos == "windows" {
			archive = filepath.Join(out, base+".zip")
			write = writeZip
		}
		if err := write(archive, files, stamp); err != nil {
			return err
		}
		fmt.Printf("built %s\n", filepath.Base(archive))
		if t.goos == runtime.GOOS && t.goarch == runtime.GOARCH {
			native = archive
		}
	}
	if native == "" {
		return fmt.Errorf("no archive for this machine (%s/%s) to smoke-test", runtime.GOOS, runtime.GOARCH)
	}

	report, err := smokeTest(native, version, work)
	if err != nil {
		return fmt.Errorf("smoke test of %s: %w", filepath.Base(native), err)
	}
	reportName := fmt.Sprintf("%s_%s_example-report.json", name, version)
	if err := os.WriteFile(filepath.Join(out, reportName), report, 0o644); err != nil {
		return err
	}
	fmt.Printf("smoke test passed; wrote %s\n", reportName)
	return writeChecksums(out, fmt.Sprintf("%s_%s_checksums.txt", name, version))
}

// sourceTime is the timestamp stored in archives: SOURCE_DATE_EPOCH if set,
// otherwise the commit time of HEAD, so rebuilding a tag gives the same bytes.
func sourceTime() (time.Time, error) {
	raw := os.Getenv("SOURCE_DATE_EPOCH")
	if raw == "" {
		out, err := exec.Command("git", "log", "-1", "--format=%ct").Output()
		if err != nil {
			return time.Time{}, fmt.Errorf("reading the HEAD commit time (set SOURCE_DATE_EPOCH instead): %w", err)
		}
		raw = strings.TrimSpace(string(out))
	}
	secs, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("bad source time %q", raw)
	}
	return time.Unix(secs, 0).UTC(), nil
}

type archiveFile struct {
	name string
	path string
	mode int64
}

func writeTarGz(dst string, files []archiveFile, stamp time.Time) error {
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return err
	}
	gz.ModTime = stamp
	tw := tar.NewWriter(gz)
	for _, f := range files {
		data, err := os.ReadFile(f.path)
		if err != nil {
			return err
		}
		hdr := &tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(data)), ModTime: stamp, Typeflag: tar.TypeReg, Format: tar.FormatPAX}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if _, err := tw.Write(data); err != nil {
			return err
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		return err
	}
	return os.WriteFile(dst, buf.Bytes(), 0o644)
}

func writeZip(dst string, files []archiveFile, stamp time.Time) error {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		data, err := os.ReadFile(f.path)
		if err != nil {
			return err
		}
		hdr := &zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: stamp}
		hdr.SetMode(os.FileMode(f.mode))
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(dst, buf.Bytes(), 0o644)
}

// smokeTest unpacks the native archive and runs the packaged binary through
// the README example. It returns the JSON report.
func smokeTest(archive, version, work string) ([]byte, error) {
	dir := filepath.Join(work, "smoke")
	bin, err := extract(archive, dir)
	if err != nil {
		return nil, err
	}

	out, code, err := runBin(bin, "", "--version")
	if err != nil || code != 0 || out != name+" "+version+"\n" {
		return nil, fmt.Errorf("--version printed %q (exit %d, %v)", out, code, err)
	}
	demo := filepath.Join(dir, "demo")
	if _, code, err = runBin(bin, "", "demo-repo", demo); err != nil || code != 0 {
		return nil, fmt.Errorf("demo-repo exited %d: %v", code, err)
	}
	args := []string{"check", "main", "feature/login", "feature/billing", "feature/docs"}
	table, code, err := runBin(bin, demo, args...)
	if err != nil || code != 1 || !strings.Contains(table, "1 of 3 pairs would conflict. Review feature/billing + feature/docs first.") {
		return nil, fmt.Errorf("check exited %d (%v), want 1 with the demo verdict:\n%s", code, err, table)
	}
	report, code, err := runBin(bin, demo, append([]string{"check", "--json"}, args[1:]...)...)
	if err != nil || code != 1 {
		return nil, fmt.Errorf("check --json exited %d: %v", code, err)
	}
	var doc struct {
		SchemaVersion int `json:"schema_version"`
		Tool          struct {
			Version string `json:"version"`
		} `json:"tool"`
		Summary struct {
			Pairs, Conflicting int
		} `json:"summary"`
	}
	if err := json.Unmarshal([]byte(report), &doc); err != nil {
		return nil, fmt.Errorf("check --json: %w", err)
	}
	if doc.SchemaVersion != 1 || doc.Tool.Version != version || doc.Summary.Pairs != 3 || doc.Summary.Conflicting != 1 {
		return nil, fmt.Errorf("unexpected JSON report: %+v", doc)
	}
	return []byte(report), nil
}

func runBin(bin, dir string, args ...string) (string, int, error) {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if stderr.Len() > 0 {
			fmt.Fprint(os.Stderr, stderr.String())
		}
		return stdout.String(), exit.ExitCode(), nil
	}
	return stdout.String(), 0, err
}

// extract unpacks archive into dir and returns the path of the executable.
func extract(archive, dir string) (string, error) {
	var bin string
	save := func(entry string, mode os.FileMode, r io.Reader) error {
		clean := filepath.Clean(filepath.FromSlash(entry))
		if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
			return fmt.Errorf("unsafe path %q in archive", entry)
		}
		path := filepath.Join(dir, clean)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, r); err != nil {
			f.Close()
			return err
		}
		if b := filepath.Base(clean); b == name || b == name+".exe" {
			bin = path
		}
		return f.Close()
	}
	if strings.HasSuffix(archive, ".zip") {
		zr, err := zip.OpenReader(archive)
		if err != nil {
			return "", err
		}
		defer zr.Close()
		for _, f := range zr.File {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			err = save(f.Name, f.Mode(), rc)
			rc.Close()
			if err != nil {
				return "", err
			}
		}
	} else {
		raw, err := os.Open(archive)
		if err != nil {
			return "", err
		}
		defer raw.Close()
		gz, err := gzip.NewReader(raw)
		if err != nil {
			return "", err
		}
		tr := tar.NewReader(gz)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", err
			}
			if err := save(hdr.Name, os.FileMode(hdr.Mode), tr); err != nil {
				return "", err
			}
		}
	}
	if bin == "" {
		return "", errors.New("no executable in the archive")
	}
	return bin, nil
}

func writeChecksums(out, file string) error {
	entries, err := os.ReadDir(out)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && e.Name() != file {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	var b strings.Builder
	for _, n := range names {
		data, err := os.ReadFile(filepath.Join(out, n))
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(sum[:]), n)
	}
	fmt.Printf("wrote %s (%d files)\n", file, len(names))
	return os.WriteFile(filepath.Join(out, file), []byte(b.String()), 0o644)
}
