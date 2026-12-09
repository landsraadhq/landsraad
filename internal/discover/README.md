# discover

## Overview
Finds and reads the `service.yaml` catalog files in one repository, through
any `io/fs.FS`: `os.DirFS` for a local checkout, a fetched remote repository,
or `fstest.MapFS` in tests. It is the first pipeline stage. The parse and
validate stages consume its `File` values, so they do no IO of their own.

## Interface
- `Filename = "service.yaml"`.
- `File{Path, Data}`: one catalog file's bytes and the path they came from.
- `Find(fsys, patterns) ([]string, error)`: returns the paths of every
  `service.yaml` directly inside the directories the patterns match, sorted
  and deduplicated.
- `CheckPattern(pattern) error`: the single definition of a usable path
  pattern. `internal/config` also calls it while it loads `repos.yaml`
  (ruling R36).
- `Load(fsys, paths, *diag.Collector) []File`.

## Invariants
- `"."` or `""` means the repository root.
- A pattern that matches nothing is not an error, because a configured
  directory can legitimately be empty.
- A pattern that can never name anything under the root (absolute, contains
  `..`, `.` or an empty element, has a trailing `/`, or has bad glob syntax)
  is an error, with a message that names the specific mistake. A run that
  silently looks at nothing must not exit clean.
- `Find` fails fast, unlike `Load`. It returns `nil, err` on the first
  invalid pattern and discards matches from earlier patterns.
- `Find` skips a match on any `fs.Stat` error, not only "not found" (sparse
  fetch sentinels included), and skips a match that is not a directory or
  has no `service.yaml` in it. None of these is reported.
- `Load` never fails fast. A file it cannot read becomes a `SevError`
  diagnostic (check `unreadable`, line 1), is left out of the result, and the
  remaining files still load. `Load` takes no repository name, so these
  diagnostics never set `Repo`.
- Paths are slash-separated and relative to the filesystem root, as `io/fs`
  requires.

## Side Effects
- Reads (`fs.Glob`, `fs.Stat`, `fs.ReadFile`) through the `fs.FS` it is
  given. It never calls `os` and makes no network calls.
- Appends diagnostics to the caller's `diag.Collector`.

## Verification
- Run: `go test -race ./internal/discover/`
