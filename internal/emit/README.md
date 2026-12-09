# emit

## Overview
Holds the type every landsraad generator returns (stage 8, EMIT, in spec §7).
A generator is a pure function that returns the files it would write, and
`cmd/` owns the one loop that puts them on disk. Because the type lives here,
`internal/scaffold`, the generators and the scorecard history writer can
share that loop without importing each other. `cmd/landsraad`,
`internal/render`, `internal/generate`, `internal/scaffold` and
`internal/scorecard` import this package.

## Interface
- `File{Path, Data}`: one file to write. `Path` is slash-separated and
  relative to a root the generator never names. `String()` returns
  `"path (N bytes)"`.
- `ValidPath(p string) bool`: the single definition of a legal `File.Path`.
- `DiffKind` (`DiffMissing` prints as "not generated yet", `DiffStale` prints
  as "out of date") and `Difference{Path, Kind}`.
- `Diff(want []File, fsys fs.FS) []Difference`: the mechanism behind
  `gen --check`.

## Invariants
- `ValidPath` rejects a path that is empty, absolute (leading `/`), contains
  `\` or `:`, is not already `path.Clean`, is `.` (the root itself, not a
  file), or is `..` or starts with `../`.
  `internal/render` (before it emits a path built from a user's filename) and
  `cmd/`'s `writeSite` (before it writes, through `safeManifestPath`) must
  both use this one function, so they cannot disagree.
- `Diff` reports only files a generator produces that are missing or stale.
  It deliberately ignores other files in `fsys`. Its result is sorted by
  path. Any `fs.ReadFile` error counts as `DiffMissing`, not only "does not
  exist": a permission error or a sparse-fs sentinel is reported as "not
  generated yet" too.

## Side Effects
- None. `Diff` only reads through the `io/fs.FS` it is given. The package
  never writes, because writing is `cmd/`'s job.

## Verification
- Run: `go test -race ./internal/emit/`
