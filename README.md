# branch-overlap

[![CI](https://github.com/AutumnTrace/branch-overlap/actions/workflows/ci.yml/badge.svg)](https://github.com/AutumnTrace/branch-overlap/actions/workflows/ci.yml)

When several branches were worked on in parallel, `branch-overlap` tells you which pairs change the same files and which pairs Git could not merge without a textual conflict, before you merge any of them.

![A terminal running "branch-overlap check main feature/login feature/billing feature/docs" in the demo repository. It lists the base main at 3d10223 and three branch tips with their short IDs and changed-path counts. Below, a table of the three pairs: feature/billing + feature/docs is a conflict in README.md (contents); feature/billing + feature/login is clean, with server/routes.go changed by both and merging cleanly; feature/docs + feature/login is clean with no shared paths. The verdict reads "1 of 3 pairs would conflict. Review feature/billing + feature/docs first.", and "echo $?" prints 1.](docs/media/check.png)

The image is the real output of the command above, rendered from a run against the demo repository by [`tools/termshot`](tools/termshot/main.go).

## Try it

You need Go 1.26 or newer and Git 2.38 or newer. No remote, account or API key is involved.

```sh
git clone https://github.com/AutumnTrace/branch-overlap
cd branch-overlap
go build -o bin/ ./cmd/branch-overlap
./bin/branch-overlap demo-repo demo
cd demo
../bin/branch-overlap check main feature/login feature/billing feature/docs
```

The same lines work in bash and PowerShell. The last command prints the table in the image and exits with status 1 (`echo $?`, or `$LASTEXITCODE` in PowerShell). The demo repository has fixed authors and commit times, so the short IDs match the image on every platform. Build the binary rather than using `go run` for this: `go run` reports any non-zero exit as 1 and adds an `exit status` line to stderr, which hides the difference between a conflict (1) and an error (2).

With a [release](https://github.com/AutumnTrace/branch-overlap/releases) binary on your `PATH`, the same example is:

```sh
branch-overlap demo-repo demo
cd demo
branch-overlap check main feature/login feature/billing feature/docs
```

On your own repository, run it from any checkout or linked worktree and name the base and the branches to compare. If you run several Claude Code sessions in separate `git worktree` directories, each on its own branch, commit their work and run the check from any one of them: it reads branch tips, not working directories.

## Example

The demo repository (built by [`internal/fixture/demo.go`](internal/fixture/demo.go), content invented for the demo) has three branches cut from `main`:

| Branch | Changes |
| --- | --- |
| `feature/login` | adds `server/login.go`; adds a route under `// Accounts` in `server/routes.go` |
| `feature/billing` | adds `server/checkout.go`; adds a route under `// Payments` in `server/routes.go`; rewrites the `Status:` line of `README.md` |
| `feature/docs` | adds `docs/setup.md`; rewrites the same `Status:` line of `README.md` |

`--json` reports each pair like this (excerpt from [`internal/cli/testdata/demo-report.json`](internal/cli/testdata/demo-report.json)):

```json
{
  "left": "feature/billing",
  "right": "feature/docs",
  "merge": "conflict",
  "overlap_paths": ["README.md"],
  "conflict_paths": ["README.md"],
  "conflicts": [{ "type": "CONFLICT (contents)", "paths": ["README.md"] }],
  "merged_tree": "f5566bc9f950aaa84dd8653e0664045aa12c141e"
}
```

`feature/billing` + `feature/login` also share a path, `server/routes.go`, but their edits are on different lines, so that pair is `"merge": "clean"` with `"overlap_paths": ["server/routes.go"]`. The document also carries the tip IDs, every branch's changed paths, the Git version and a summary (`"conflicting": 1, "shared_clean": 1, "disjoint": 1`).

## How it decides

Comparing the lists of changed files is not enough. It cannot tell two edits to different lines of a file (Git merges them) from two edits to the same line (conflict), and it misses conflicts that renames move to a path only one branch touched. So for every pair, `branch-overlap` asks Git to do the merge, in memory:

1. `git version` must be 2.38 or newer, and a trivial `git merge-tree --write-tree -z --name-only <base> <base>` must succeed. Both are checked before any pair is compared, so an unsupported Git fails with one message.
2. One `git for-each-ref` call resolves every `refs/heads/<branch>` at once. From then on only commit IDs are used, so a branch moving mid-check cannot mix two states.
3. `git merge-base --is-ancestor` confirms the base is in every branch.
4. `git diff-tree -r -z --name-only --no-renames <base> <tip>` lists each branch's changed paths, NUL-delimited, so names with spaces or non-ASCII characters arrive intact. With renames off, a rename counts as its old and its new path.
5. For each pair, `git merge-tree --write-tree -z --name-only <tipA> <tipB>` merges the two tips using their real merge base. Exit status 0 is a clean merge and 1 is a conflict; anything else is a Git failure, reported on stderr with exit status 2, never as a conflict. The `-z` output (tree ID, conflicted paths, then typed messages) is parsed field by field in [`internal/overlap/mergetree.go`](internal/overlap/mergetree.go).

`merge-tree` prints conflicted paths relative to the current directory, so every command runs from the top of the working tree; paths in the report are always relative to the repository root.

None of these commands touch refs, the index or a working tree. `merge-tree` does write the merged tree, and blobs with conflict markers, to the object database. Nothing points at them, and `git gc` prunes them once they are older than `gc.pruneExpire` (two weeks by default).

The directory-rename test shows why the merge matters. One branch moves `lib/a.txt` and `lib/b.txt` to `pkg/`, the other adds `lib/c.txt`. The two branches share no path, yet Git reports `CONFLICT (directory rename suggested)` at `pkg/c.txt`, and so does the report.

## Verify it

```sh
go test ./...
```

That runs 42 tests and 6 subtests. The integration tests build real repositories with the installed `git` (the fixture builder is [`internal/fixture`](internal/fixture/fixture.go)) and pass every check through a helper that records refs, `HEAD`, a SHA-256 of the index file, `git status --porcelain=v1 -z`, `git worktree list` and merge-state files before and after, and fails if anything differs. `TestSnapshotNoticesChanges` moves and adds a ref, switches `HEAD`, stages a file, edits the working tree and leaves a `MERGE_HEAD` behind, and checks that the snapshot catches each one.

| Acceptance case | Test |
| --- | --- |
| Disjoint edits | `TestDisjointEdits` |
| Same file, different lines, clean | `TestSameFileDifferentLinesMergesCleanly` (also reads the merged blob) |
| Same line, conflict | `TestSameLineConflict` |
| Rename/edit | `TestRenameEditConflictsAtTheNewPath`, `TestDirectoryRenameConflictWithNoSharedPath` |
| Spaces (and non-ASCII) in paths | `TestPathsWithSpacesAndNonASCII`, `TestRenameEditConflictsAtTheNewPath` |
| Missing ref | `TestMissingBranchIsInvalidInput`, `TestExitStatus` |
| Refs, index, status unchanged | every integration test via `checkWith`; `TestSnapshotNoticesChanges` |
| Dirty unrelated file survives | `TestDirtyWorkingTreeSurvives` (unstaged, staged and untracked) |
| Conflict vs Git failure | `TestMergeTreeFailureIsNotAConflict`, `TestUnparsableConflictOutputIsAnError` |
| Startup probe | `TestOldGitIsRejectedAtStartup`, `TestMergeTreeProbe` |
| Linked worktrees, subdirectory, bare repository | `TestRunsFromALinkedWorktree`, `TestPathsAreRepositoryRelativeFromASubdirectory`, `TestBareRepository` |
| Exit status 0, 1, 2 and stderr only | `TestExitStatus` |
| Deterministic output | `TestReportIgnoresArgumentOrderAndRepeats`, `TestDemoCommitIDsAreStable`, golden files in `internal/cli/testdata` |
| Pairwise limitation, demonstrated | `TestPairwiseCleanCanStillConflictInSequence` |

CI runs the same tests on Linux, macOS and Windows, the race detector on Linux, the README example (expecting exit status 1), and the release build with its smoke test.

## Supported scope

- Tips are local branches (`refs/heads/*`). The base is any revision that names a commit (a branch, a tag, a commit ID, `main~1`) and must be an ancestor of every tip.
- Only committed revisions are compared. Uncommitted changes in any worktree are left out.
- Results are pairwise: two or more branches give every pair.
- Works from the main checkout, a linked worktree, a subdirectory or a bare repository.
- Git 2.38 or newer. Tested with SHA-1 repositories; the parser also accepts 64-character SHA-256 IDs.
- The repository's own Git configuration applies, as it would for `git merge`.

## Limitations

| Limitation | Concrete consequence |
| --- | --- |
| Uncommitted work is not compared. | If one worktree has an unsaved edit to the line another branch changed, the pair is still reported clean; the conflict appears once that edit is committed. |
| Pairwise only. | Three branches can each merge cleanly with each other and still conflict in sequence. In `TestPairwiseCleanCanStillConflictInSequence`, two branches each move one of the two files in `lib/` to `pkg/` and a third adds `lib/c.txt`: every pair is clean, but after the first two are merged `lib/` has moved as a whole and the third conflicts. The check does not try integration orders. |
| A clean textual merge says nothing about the code. | If one branch renames a function in one file and another branch adds a call to the old name in a different file, the pair is clean and the build still breaks. |
| The base must be an ancestor of every tip. | If `main` moved on after the branches were cut, `check main ...` exits 2; pass the fork point instead (for example `$(git merge-base main feature/a)` when all branches share it). |
| Each pair writes unreachable objects. | Ten branches are 45 pairs, each adding a merged tree to `.git/objects` until `git gc` prunes it. |
| Repository merge settings change the answer. | With `merge.directoryRenames=true` (or `false`) the directory-rename case in the tests merges cleanly; with Git's default it conflicts. The report matches what `git merge` would do with the same settings. |
| Paths that are not valid UTF-8 are replaced in JSON. | Go's JSON encoder turns invalid bytes into U+FFFD, so such a path in `--json` cannot be matched byte for byte. The table prints the raw bytes. |

## Commands

| Task | Command |
| --- | --- |
| Build | `go build -o bin/ ./cmd/branch-overlap` |
| Test | `go test ./...` |
| Race detector (needs cgo) | `go test -race ./...` |
| Lint | `gofmt -l . && go vet ./...` |
| Create the demo repository | `./bin/branch-overlap demo-repo demo` |
| Run the demo from the clone | `./bin/branch-overlap check --repo demo main feature/login feature/billing feature/docs` |
| Accept changed golden output | `go test ./internal/cli -update` |
| Regenerate the screenshot | `go run ./tools/termshot -html docs/media/check.html -png docs/media/check.png -chrome <path to Chrome or Chromium>` |
| Build release assets locally | `go run ./tools/release -version 0.1.0 -out dist` |
| Publish a release | add `## X.Y.Z` to `CHANGELOG.md` and `docs/releases/vX.Y.Z.md`, then push the tag `vX.Y.Z` |

`tools/release` cross-builds Linux, macOS and Windows binaries for amd64 and arm64 with `CGO_ENABLED=0`, packs each with `LICENSE` and this README (`.tar.gz`, or `.zip` for Windows), unpacks the archive for the current machine and runs the packaged binary through `--version`, `demo-repo` and the README example (expecting exit status 1), saves that run's `--json` output as the example report, and writes `branch-overlap_X.Y.Z_checksums.txt`. The [release workflow](.github/workflows/release.yml) runs the tests on all three systems for the tagged commit, then this tool, then `gh release create` with the notes file.

## Exit status and JSON

| Status | Meaning |
| --- | --- |
| 0 | The check completed and no pair conflicts. |
| 1 | The check completed and at least one pair would conflict. |
| 2 | Invalid input (unknown branch, base not an ancestor, bad option, not a repository) or a Git failure. The reason is on stderr and stdout stays empty. |

The JSON document has `schema_version`, `tool`, `git_version`, `scope`, `base`, `branches` (with `changed_paths`), `pairs` (`left`, `right`, `merge`, `overlap_paths`, `conflict_paths`, `conflicts`, `merged_tree`) and `summary`. Branches are sorted by name and pairs in review order, so the same repository state always gives the same bytes apart from `tool.version` and `git_version`. `schema_version` goes up when a field is renamed, removed or changes meaning; new fields can appear without a bump.

## Tested toolchain

Windows 11 Pro 10.0.26200, Go 1.27.4 windows/amd64, Git 2.55.0.windows.5. Results from a fresh clone are recorded in [docs/verification.md](docs/verification.md). macOS and Linux are covered by CI, not by a local run.

## License

[MIT](LICENSE)
