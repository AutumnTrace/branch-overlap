# Verification record

What was run, where, and what came out. Commands ran in a fresh `git clone` of commit `591af2a` (the parent of the commit that adds this file; that commit also rewords two README sentences and changes no code).

## Machine

- Windows 11 Pro 10.0.26200, x64
- Go 1.27.4 windows/amd64; Go 1.26.0 windows/amd64 (fetched with `GOTOOLCHAIN=go1.26.0`) for the `go 1.26.0` minimum in `go.mod`
- Git 2.55.0.windows.5
- Git Bash 5.3.15 and Windows PowerShell 5.1.26100

Date: 2026-11-27.

## README quick start

```sh
go build -o bin/ ./cmd/branch-overlap
./bin/branch-overlap demo-repo demo
cd demo
../bin/branch-overlap check main feature/login feature/billing feature/docs
```

| Command (in `demo/`) | Exit status | Result |
| --- | --- | --- |
| `check main feature/login feature/billing feature/docs` | 1 | Output byte-identical to `internal/cli/testdata/demo-table.txt` (the text in the README image) |
| `check --json main feature/login feature/billing feature/docs` | 1 | Identical to `internal/cli/testdata/demo-report.json` once `git_version` and `tool.version` are normalized |
| `check main feature/login feature/docs` | 0 | No pair conflicts |
| `check main feature/login feature/nope` | 2 | stderr: `branch-overlap: feature/nope is not a local branch (refs/heads/feature/nope does not exist)`; stdout empty |

The same build, `demo-repo` and headline lines were run in Windows PowerShell 5.1 from a second fresh clone of the previous commit, which had the same code: same verdict, `$LASTEXITCODE` 1.

## Tests and lint

| Command | Result |
| --- | --- |
| `gofmt -l .` | no output |
| `go vet ./...` | no findings |
| `go test -count=1 ./...` | exit 0; 42 tests and 6 subtests passed, 0 failed; about 5 s wall time |
| `GOTOOLCHAIN=go1.26.0 go vet ./...` and `go test -count=1 ./...` | all five test packages `ok` |

`go test -race` was not run locally: the race detector needs cgo, and this machine has no C compiler. CI runs it on Linux.

## Release build

```sh
go run ./tools/release -version 0.1.0 -out dist
cd dist && sha256sum -c branch-overlap_0.1.0_checksums.txt
```

- Built `branch-overlap_0.1.0_{darwin,linux}_{amd64,arm64}.tar.gz` and `branch-overlap_0.1.0_windows_{amd64,arm64}.zip` (1.29 to 1.52 MB each), the example report and the checksum file.
- The smoke test unpacked `windows_amd64.zip` and ran the packaged binary: `--version` printed `branch-overlap 0.1.0`; `demo-repo`, then the headline check exited 1 with the expected verdict; `--json` exited 1 with `schema_version` 1, `tool.version` `0.1.0`, 3 pairs, 1 conflicting.
- `sha256sum -c`: 7 of 7 OK.
- A second run into another gitignored directory produced a byte-identical checksum file, so the archives are reproducible from a clean tree. (Building into a directory Git does not ignore marks the binaries `vcs.modified=true` and changes them.)

## Not verified here

- Linux and macOS runs, and the packaged Linux/macOS/arm64 binaries: covered by `ci.yml` and `release.yml`, which have not run yet because the repository has not been pushed.
- The `release.yml` publish step (`gh release create`).
- Git versions other than 2.55.0; 2.38 is the documented minimum because it introduced `merge-tree --write-tree` with `-z` and `--name-only`.
- SHA-256 object-format repositories.
