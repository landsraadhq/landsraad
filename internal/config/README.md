# config

## Overview
Loads the repository-level YAML files: `teams.yaml`, `repos.yaml` and
`standards.yaml`. Each loader takes the path and the bytes, never a
filesystem, always returns a value a caller can use, and reports problems as
diagnostics. It also checks entity owners against `teams.yaml`. Imports
`internal/catalog`, `internal/diag`, `internal/discover`, `internal/schema`
and `internal/yamlerr`.

## Interface
- Teams: `Team`, `Teams`, and `LoadTeams(path, data, *diag.Collector)`.
  `Teams` provides `Get`, `Names` (sorted) and `ValidateOwners(*catalog.Catalog,
  *diag.Collector) *Owners`. `Owners` provides `Catalog()` and `Of(e)`.
- Repos: `Repo` (`URL`, `Paths`, `Local`, `Ref`, `Host`, `Name`, plus a
  provenance field `Line`), `Repos`, and `LoadRepos(path, data,
  *diag.Collector)`. `Repo` provides `Identity`, `HostKind` and
  `PathsRejected`. `Repos` provides `Loaded`, `LocalRepo` and
  `LocalPatterns() ([]string, LocalSource)`, where `LocalSource` is one of
  `LocalMarked`, `LocalAssumedFirst`, `LocalDefaulted` or `LocalRejected`.
  The package also exports `DefaultPatterns()` and `HostKinds()`.
- Standards: `Standards`, `LoadStandards(path, data, *diag.Collector)` and
  `DefaultStandards()`. `Standards` provides `Loaded`, `Severity(check,
  tier)`, `AppliesTo(check, kind)`, `Checks` (sorted), `IsExternal`, `Param`
  and `StaleAfterDays`. Related types are `CheckStandard` and `Severity`
  (`SevRequired`, `SevWarn`, `SevInfo`, `SevSkip`).
- Embedded files: `StandardsSchema` (`standards.schema.json`) and
  `DefaultStandardsYAML` (`standards.default.yaml`, spec §6's matrix, the
  standard used when a repository has no `standards.yaml`; `landsraad init`
  does not write it).

## Invariants
- `teams.yaml` and `repos.yaml` decode with `KnownFields(true)`, so a typo in
  a key is an error, not a silent fallback. `standards.yaml` is checked
  against `StandardsSchema` first, and its violations are relabelled
  `standards-schema`. `standards-schema` is also reported if the embedded
  schema itself fails to compile.
- Decode failures are reported as `teams-parse`, `repos-parse` and
  `standards-parse`. `LoadTeams` also reports a team with no name as
  `teams-parse` and a repeated name as `teams-duplicate`, and skips that
  entry.
- A file that fails to decode (or, for `standards.yaml`, fails the schema)
  leaves `loaded` false, and every loader still returns a usable empty
  value. `Loaded()` means "decoded", not "no diagnostics": `LoadTeams` sets
  it after reporting per-entry `teams-parse` or `teams-duplicate`, and
  `LoadRepos` sets it before `validateRepos` runs. Callers check `Loaded()`
  so they do not report a second diagnostic for a failure that was already
  reported.
- `Owners` is created only by `ValidateOwners`, and it holds the catalog that
  was checked. `Owners.Of` panics if the `Owners` is nil or was not built by
  `ValidateOwners` (ruling R58). When `teams.yaml` did not parse,
  `ValidateOwners` adds one `SevInfo` `owners-skipped` note instead of
  inventing `unknown-owner` errors. Empty owners are left to the schema. An
  `unknown-owner` hint suggests the closest team within Levenshtein distance
  3.
- `Standards.Severity` returns `SevSkip` for an unknown check, a tier with no
  entry, or tier 0. `AppliesTo` returns true when the check has no
  `appliesTo` list or is unknown (ruling R53). `StaleAfterDays` defaults to
  14.
- `DefaultStandards` panics if the embedded YAML does not load, because an
  empty matrix would report a perfect score.
- `Repo.Identity` is `Name`, or else the URL's basename without `.git`. It is
  empty when there is no URL. `HostKind` returns a stated `host:` as `kind`,
  with known=false if it is not one of `HostKinds()`. Without `host:`, it
  infers only `github.com` and `gitlab.com` (case-insensitive) and returns
  known=false for any other hostname; it never guesses. `LoadRepos` runs
  `validateRepos`, which reports `repos-path` (using
  `discover.CheckPattern`), `repos-url`, `repos-local`,
  `repos-duplicate-name` and `repos-host`. These checks run during
  `validate`, which fetches nothing.
- `validateRepos` removes rejected patterns from `Repo.Paths`, so they never
  reach `discover.Find`; `PathsRejected` is true when every pattern was
  rejected. A URL that does not start with `https://` is reported as
  `repos-url`, and the later checks (`repos-local`, `repos-duplicate-name`,
  `repos-host`) are skipped for that entry.
- With no `paths:`, the local repository falls back to `DefaultPatterns()`
  (`.`, `services/*`, `workers/*`, `libs/*`, `topics/*`).
- Package-level vars: the embedded `StandardsSchema` and
  `DefaultStandardsYAML`, the unexported arrays `defaultPatterns` and
  `hostKinds` (read through `DefaultPatterns()` and `HostKinds()`, which
  return fresh copies), and the `configNouns` table. Nothing mutates them.
  The package has no `init()` and no `sync.Once`.

## Side Effects
- None beyond appending to the caller's `diag.Collector`. The package does no
  `os` access and no network access: `net/url` is used only to parse
  hostnames. `DefaultStandards` can panic, which signals a broken build.

## Verification
- Run: `go test -race ./internal/config/`
