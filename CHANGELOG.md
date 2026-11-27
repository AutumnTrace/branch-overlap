# Changelog

## 0.1.0

First release.

- `branch-overlap check <base> <branch> <branch>...` compares every pair of
  local branches: the paths both branches changed since the base, and
  whether `git merge-tree --write-tree` predicts a textual conflict.
- Table output in review order (conflicts, then shared-but-clean pairs, then
  disjoint pairs), or `--json` with `schema_version: 1`.
- Exit status 0 (no conflict), 1 (predicted conflict), 2 (invalid input or a
  Git failure). Diagnostics go to stderr.
- `branch-overlap demo-repo <dir>` builds the repository used in the README.
- Refs, HEAD, the index, the working tree and the worktree list are left
  unchanged; the tests assert this after every check.
- Release archives for Linux, macOS and Windows (amd64 and arm64), SHA-256
  checksums and an example JSON report.
