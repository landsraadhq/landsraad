# internal

## Overview

The pipeline stages behind the `landsraad` binary. Each package is a typed,
mostly pure stage or a value type shared between stages. Reads take `io/fs.FS`,
writes are returned as `emit.File`, and every problem is appended to a
`*diag.Collector` instead of failing fast. `cmd/landsraad` composes these stages
and is the only layer that touches the disk, runs processes or listens on a
socket.

Pipeline order (spec §7): `discover` → `catalog` (parse, merge, file checks,
resolve) → `config` (owners against `teams.yaml`, standards) → `scorecard`
(stage 6 ingest, stage 7 score) → `generate` / `render` (stage 8, emit).

## Subdirectories & Boundaries

- catalog: [./catalog/README.md](./catalog/README.md) - Entity model, `ParseFile`/`ParseAll`, `NewCatalog` (duplicate names), `CheckFiles` through `Sources`, and `Catalog.Resolve` → `Graph` (refs, cycles).
- config: [./config/README.md](./config/README.md) - Loads `teams.yaml`, `repos.yaml` and `standards.yaml`; `Teams.ValidateOwners` → `Owners`; embeds the standards schema and the default matrix.
- diag: [./diag/README.md](./diag/README.md) - `Diagnostic`, `Collector` (sorted, deterministic) and the `text`/`json`/`github`/`gitlab` formatters.
- discover: [./discover/README.md](./discover/README.md) - Stage 1: finds and reads `service.yaml` files by glob through any `fs.FS`; owns `CheckPattern`.
- emit: [./emit/README.md](./emit/README.md) - The `File` type every generator returns, `ValidPath` (the single definition of a legal output path) and `Diff` (behind `gen --check`).
- fetch: [./fetch/README.md](./fetch/README.md) - GitHub and GitLab repositories as a sparse `io/fs.FS`; the only package that imports `net/http`.
- generate: [./generate/README.md](./generate/README.md) - Pure generators for CODEOWNERS, the Alertmanager routing fragment and the Slack channel map.
- mdtext: [./mdtext/README.md](./mdtext/README.md) - Dependency-free front-matter stripping and empty-body detection, shared by `render/md` and `scorecard`.
- render: [./render/README.md](./render/README.md) - Stage 8 static-portal renderer (`Site` → `[]emit.File`), its Markdown dialect in `render/md`, and the embedded `web/` templates and assets.
- scaffold: [./scaffold/README.md](./scaffold/README.md) - The starter files `landsraad init` writes into a user's repository (a one-way door).
- schema: [./schema/README.md](./schema/README.md) - Validates `service.yaml` against the embedded JSON Schema (`schema.Raw`).
- scorecard: [./scorecard/README.md](./scorecard/README.md) - Stage 6 `Ingest` of CI check results and stage 7 `Score` against `standards.yaml`, plus `scorecard-history.csv`.
- sparsefs: [./sparsefs/README.md](./sparsefs/README.md) - The `ErrNotFetched` / `ErrNotListed` sentinels, so stages can name them without importing `fetch`.
- yamlerr: [./yamlerr/README.md](./yamlerr/README.md) - Translates yaml.v3 decode errors into YAML-editor wording.

## Boundaries enforced across all packages

Enforced by `scripts/check-rules.sh` (`task lint`) and `.claude/hooks/`:

- No non-test file imports `os` or `os/*`.
- No `sync.Once` and no `init()`. These two are the only package-state checks.
  The rule is no *mutable* package state, and nothing lints package-level vars.
  Immutable ones exist and are allowed: the `//go:embed` values (`schema.Raw`,
  `config.StandardsSchema`, `config.DefaultStandardsYAML`,
  `scorecard.CheckResultsSchema`, `render.webFS`), sentinel errors (for
  example `sparsefs.ErrNotFetched`), unexported lookup tables (for example
  `catalog.allKinds`, `config.defaultPatterns`), compiled regexps in
  `yamlerr` and `render/md`, `md.KindAdmonition`, and `var _ Iface = ...`
  interface assertions. By convention nothing writes to them after startup.
- Only `fetch` imports `net/http` or bare `net`. The one request made inside a
  stage is docs-fresh during `scorecard.Score`, through the injected
  `scorecard.Env.LastEdit` callback (ruling R35).
- Tests assert exact diagnostic strings. Only one form of this is enforced:
  the script rejects `strings.Contains` against `.Message` or `.Hint` in
  `*_test.go` files. Other substring checks are not detected.
