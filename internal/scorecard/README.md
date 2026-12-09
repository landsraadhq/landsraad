# scorecard

## Overview

Measures catalog entities against the team standard (`standards.yaml`). Spec D3 splits
checks in two: hermetic checks computed in-binary, and expensive checks reported into
the tool by CI as `CheckResults` YAML under `.landsraad/checks/`. Implements pipeline
stage 6 (`Ingest`) and stage 7 (`Score`), plus the trend file
`scorecard-history.csv`. Everything from outside a check arrives through `Env`.

| File | Role |
|---|---|
| [check.go](./check.go) | `Status`, `Result`, `Check`, `Env`, `LastEditFunc` |
| [score.go](./score.go) | Stage 7 `Score`, entity/team/catalog aggregation, gating, exemptions |
| [hermetic.go](./hermetic.go) | The five in-binary checks, `Unreadable` |
| [ingest.go](./ingest.go) | Stage 6 `Ingest`, precedence, staleness, bare-name resolution |
| [ingest.schema.json](./ingest.schema.json) | JSON Schema for CheckResults files (embedded) |
| [history.go](./history.go) | `AppendHistory` |

## Interface

- Types: `Status` (`pass`, `fail`, `error`, `not-reported`, `stale`, `exempt`,
  `not-applicable`) with `Passed()`; `Result{Check, Status, Detail, URL}`;
  `Check{ID, Run}`; `Env{Sources, Now, MaxDocsAgeDays, LastEdit}`;
  `LastEditFunc func(repo, path string) (time.Time, bool)`.
- Stage 7: `Score(cat, std, reported, env, c) *Scorecard`; `Scorecard.Entities`,
  `Scorecard.Teams()`, `Scorecard.Score()`; `EntityScore{Ref, Tier, Owner, Results,
  Passed, Applicable}` with `Score()` and `Fails(gate, std)`; `TeamScore`.
- Stage 6: `Ingest(src, cat, staleAfterDays, now, c) map[catalog.Ref]map[string]Reported`;
  `Reported` with `Location()`; `ChecksDir` (`.landsraad/checks`);
  `IsCheckResultsFile`; `CheckResultsSchema` (embedded bytes).
- Used outside this package: `validate` (`cmd/landsraad`) uses
  `BareNameMatches`, `AmbiguousNameDiagnostic`, `CheckResultEntities`,
  `Unreadable`, `ChecksDir`, `CheckResultsSchema` and `IsCheckResultsFile`;
  the content planner in `cmd/landsraad/repos.go` uses `ChecksDir` and
  `IsCheckResultsFile`; `internal/render` uses `Unreadable` for
  `docs-unreadable`.
- Ingest diagnostic check IDs: `checks-unreadable`, `checks-parse`, `checks-generated-at`, `checks-tie`, `checks-unknown-entity`
  (all `SevError`); `checks-bare-name` (`SevWarn`); `checks-ambiguous-name`,
  whose severity the caller passes to `AmbiguousNameDiagnostic` (`SevError`
  from `Ingest`, `SevWarn` from `validate`). A file that violates the
  check-results schema is reported by `schema.Validator` under check `schema`,
  not renamed the way config renames to `standards-schema`. `checks-schema`
  fires only when the embedded schema itself fails to compile.
- `HermeticChecks()` — `owner-set`, `runbook-present`, `alerts-parse`,
  `slo-defined`, `docs-fresh`; a fresh slice per call.
- `AppendHistory(existing []byte, sc, now) emit.File`; `HistoryPath`.

## Invariants

- Check IDs are a contract (standards.yaml, CI-written check files, history CSV);
  renaming one rewrites history.
- Only `pass` counts toward the numerator. `not-reported` and `stale` stay in the
  denominator (R3); `exempt` (R4) and `not-applicable` (R53) leave it; only
  `required`/`warn` severities are applicable (R2). `EntityScore.Fails` must exclude
  the same statuses the denominator does.
- An empty denominator scores 0, not 1. Entities with tier 0 are not scored (R1).
- In `Score`, `not-applicable` is decided before exemptions, then exempt, then
  external, then hermetic. A standards check with no hermetic implementation and not
  `source: external` emits a `standards-unknown-check` warning and is then dropped
  from that entity's results and denominator. The warning repeats once per scored
  entity whose tier is not `skip`, whose kind the check applies to and that is not
  exempt from it, because `diag.Collector.Add` does not deduplicate.
- Exemptions that waive nothing (unknown check, check not applicable to the kind,
  expired `until`) each emit a distinct warning: `exemption-unknown-check`,
  `exemption-not-applicable`, `exemption-expired`.
- A check never passes on a file it could not read: read errors are `error`, and
  `sparsefs.ErrNotFetched` / `ErrNotListed` are worded as landsraad bugs (`Unreadable`).
- `docs-fresh` returns `not-reported` when `Env.LastEdit` is nil or answers false;
  default age limit 180 days when `MaxDocsAgeDays <= 0`.
- Ingest: newest `generatedAt` wins; an equal timestamp from a different producer or
  location is a `checks-tie` error, but the result ingested first stays in the map
  and is still scored. Staleness is applied only after every repository
  is ingested (`applyStaleness`). Absent `ChecksDir` is not an error; an unlistable one
  is (`checks-unreadable`). A CheckResults file may report on entities in another
  repository (R31).
- Output ordering is deterministic: results sorted by check ID, teams by name,
  repositories via `Sources.Names()`, history lines sorted.
- `AppendHistory` replaces only today's (UTC) rows and loses no other row,
  including rows in unrecognised formats. It is not byte-preserving: it trims
  `\r`, drops blank lines and repeated headers, writes one header, and re-sorts
  every row, so order and line endings can change.
- Package rules: no `os`/`os/*`, no `net`/`net/http`, no `init()`/`sync.Once`.
  `CheckResultsSchema` is the one `//go:embed` package var, exempt and never mutated.

## Side Effects

- Reads only through `io/fs.FS` from `catalog.Sources` (runbook, alerts, docs index,
  `.landsraad/checks/*`). No disk writes: `AppendHistory` returns an `emit.File` for
  `cmd/` to write.
- Network, indirectly: `docs-fresh` calls the injected `Env.LastEdit` during `Score`.
  `cmd/landsraad/build.go` `multiLastEdit` (used by `build` and `serve`) answers from
  git for the local repository and from the host's commit API for fetched ones, so
  stage 7 makes requests per entity path asked about (R35). `score` uses
  `gitLastEdit` (`cmd/landsraad/lastedit.go`), which answers from local git only.
- Failures inside that callback are recorded by `cmd/`, not here:
  `workspace.TakeLastEditFailures` (`cmd/landsraad/repos.go`) must be drained after
  `Score` in `cmd/landsraad/build.go`. Both orders compile; the project CLAUDE.md
  states the ordering is held by a behavioural test, not the type checker.
- Emits diagnostics into the caller's `*diag.Collector`.
- No clock reads: time comes from `Env.Now` / the `now` argument.

## Verification

- Run: `go test -race ./internal/scorecard/`
