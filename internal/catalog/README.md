# catalog

## Overview
Holds the entity model, and the pipeline stages that turn `service.yaml`
bytes into a merged, validated and resolved catalog. The stages run in this
order: parse (`ParseFile`/`ParseAll`), merge (`NewCatalog`), file checks
(`CheckFiles`), then resolve (`Catalog.Resolve`, which returns a `Graph`).
`Sources` maps each repository to its filesystem, so a catalog merged from
several repositories can still read each entity's own files. Imports
`internal/diag`, `internal/discover`, `internal/yamlerr` and
`internal/sparsefs`.

## Interface
- Model: `APIVersion = "landsraad/v1"`, `Kind` with the eight `Kind*`
  constants (`Service`, `Worker`, `Cron`, `Library`, `Topic`, `Database`,
  `API`, `Resource`), `AllKinds()`, `Kind.Valid()`. The struct types are
  `Entity`, `Metadata`, `Spec`, `Link`, `SLO`, `Runtime` and `Exemption`.
- `Entity` methods: `Ref()`, `Location()` (`"repo:path"`, or `"path"` when
  the repository has no name), and `RefLine(field, i)`. The field names are
  the constants `FieldDependsOn` and `FieldProvidesApis`.
- `Ref{Kind, Name}`: `String()` renders the canonical form
  `"service:ledger-api"`. `ParseRef(s)` parses that form.
- Parse: `ParseFile(repo, path, data, *diag.Collector) (*Entity, bool)` and
  `ParseAll(repo, []discover.File, *diag.Collector)`.
- Merge: `NewCatalog(entities, *diag.Collector) *Catalog`, plus
  `Catalog.Entities()` and `Catalog.Lookup(Ref)`. `Entities()` returns the
  catalog's own slice, not a copy. Callers must not write to it.
- Resolve: `Scope` (`FullCatalog`, `LocalOnly`) and
  `Catalog.Resolve(scope, *diag.Collector) *Graph`. `Graph` provides
  `DependsOn`, `Dependents` and `Cycles() []Cycle`.
- Files: `Sources` (`map[string]fs.FS`) with `SingleSource`, `For(e)`, `Get`,
  `Names` and `With`. Related functions are `MissingSourceDiagnostic(e,
  check)`, `CheckFiles(Sources, *Catalog, *diag.Collector)` and
  `DocsIndex(fsys fs.FS, docsDir) (string, bool)`. `DocsIndex` takes a plain
  `fs.FS`, so the caller picks the entity's filesystem itself (for example
  with `Sources.For`).

## Invariants
- Entity names are flat and unique per `(kind, name)`. `NewCatalog` sorts by
  (`SourceRepo`, `SourcePath`), the first entity keeps the index slot, and
  each later duplicate is reported as `duplicate-name`.
- `Catalog` has only unexported fields, so `NewCatalog` is the only way to
  build one. A `Graph` with data comes only from `Resolve`. A zero `Graph{}`
  compiles and reports no cycles, and that limit is enforced by convention,
  not by the type checker.
- `ParseFile` accepts exactly one YAML document. Extra non-empty documents
  are reported as `yaml-documents`. Other failures are reported as
  `yaml-parse` (unparseable or empty file) and `yaml-decode` (wrong types,
  worded in service.yaml terms through `catalogNouns`). `ParseFile` attaches
  `SourceRepo`, `SourcePath` and `NameLine` (never 0), and records the line of
  each item in `dependsOn` and `providesApis`, following YAML aliases (ruling
  R52).
- `RefLine` falls back to `NameLine`, so a diagnostic never points at line 0.
- `ParseRef` matches the kind case-insensitively and takes the name verbatim.
- `Resolve` reports `malformed-ref` under either scope. It reports
  `dangling-ref` only under `FullCatalog`, because under `LocalOnly` the
  target may live in another repository. `providesApis` references are
  validated but never become graph edges. Edges, and the cycles `Cycles()`
  returns, are deterministic. `Cycles` reports one cycle per DFS back-edge:
  it is non-empty exactly when a loop exists, and every cycle it returns is
  real, but it reports neither every loop nor every entity on one (with
  a→b, a→c, b→d, c→b, d→a it returns only a→b→d; c is on a loop too).
  `cycleKey` (sorted node names) deduplicates the one case that repeats a
  loop: a `dependsOn` reference listed twice, which the schema allows
  (`TestCyclesReportsALoopOnceWhenAnEdgeIsListedTwice`). A finished node is
  never revisited, so the key never merges distinct cycles.
- References resolve by exact `Ref` only. `NewCatalog` indexes each entity
  under `e.Ref()` and `Resolve` looks up that exact ref. `Metadata.Aliases`
  is parsed and passed to the renderer, but nothing resolves a reference
  through an alias. Design D12 intends alias resolution; it is not built yet.
- `CheckFiles` checks `spec.path`, `spec.runbook`, `spec.docs` (which must be
  a directory) and `spec.alerts`, and skips any that are empty. It can report
  `invalid-path` (absolute, `..`, or otherwise invalid), `unlisted-path` (the
  path is under no listing a sparse fetch made, `sparsefs.ErrNotListed`),
  `missing-file`, or `unknown-repo` (through `MissingSourceDiagnostic`). A
  `spec.docs` that names a file is also reported as `missing-file`, with the
  message "... which is a file but must be a directory".
- `DocsIndex` is the only answer to "which file is the docs index". It tries
  `index.md`, then `_index.md` (ruling R51).
- The package-level arrays (`allKinds`, `docsIndexNames`) are unexported, so
  no importer can change what the package believes. `AllKinds()` returns a
  fresh copy of `allKinds`. `docsIndexNames` has no accessor on purpose:
  `DocsIndex` is the only answer to which file is the index. `catalogNouns`
  is also package-level but is never written.
- `Sources.With` returns a copy and never mutates the receiver (ruling R33).
  A nil `Sources` is safe to read.

## Side Effects
- `CheckFiles` calls `fs.Stat` through the `fs.FS` that `Sources.For` gives
  it, and `DocsIndex` through the `fs.FS` its caller passes. With a sparse remote filesystem this makes no network requests
  (ruling R24). There is no `os` access, no network access and no
  `init()`/`sync.Once`.
- Every stage appends to the caller's `diag.Collector` and keeps going, so
  one bad file never hides the problems in the others.

## Verification
- Run: `go test -race ./internal/catalog/`
