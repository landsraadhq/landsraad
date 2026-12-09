# diag

## Overview
Collects validation problems so one run reports all of them, and renders them
for a terminal, JSON, GitHub Actions or GitLab Code Quality. Nothing in
landsraad fails fast: every stage appends a `Diagnostic` to a `Collector` and
continues. The pipeline stages that report problems (`catalog`, `config`,
`discover`, `generate`, `render`, `schema`, `scorecard`) depend on this one.
`fetch` does not: it returns plain Go `error`s to its caller in `cmd/`.

## Interface
- `Severity` (`SevInfo`, `SevWarn`, `SevError`): has `String`, `MarshalJSON`
  and `UnmarshalJSON`. JSON uses the names `"info"`, `"warn"` and `"error"`,
  never the iota integer.
- `Diagnostic`: `Severity`, `Repo`, `File`, `Line`, `Entity`, `Check`,
  `Message`, `Hint`.
- `Collector`: `Add`, `Len`, `Diagnostics()` (a sorted copy), `HasErrors()`.
  The zero value is ready to use.
- `Formatter` interface (`Name`, `Write(io.Writer, []Diagnostic)`), with the
  built-ins `Text{ShowRepo bool}`, `JSON`, `GitHub` and `GitLab`.
- `Formatters()` (name to formatter map), `Lookup(name)`, `FormatNames()`
  (sorted).
- `Plural(n, one, many)`: renders a count with the right noun.

## Invariants
- `File` and `Line` are required. A diagnostic the reader cannot navigate to
  is a bug (`Diagnostic` doc comment).
- `Collector.Diagnostics()` sorts by (file, line, check, message, severity,
  entity, repo, hint), so output order does not depend on insertion order or
  on filesystem walk order.
- Only `SevError` makes `HasErrors()` true, so only an error affects the exit
  code.
- `Collector` is not safe for concurrent use, because the pipeline runs on a
  single goroutine.
- Adding a format means adding a type and one line in `Formatters()`. The
  package has no `init()` self-registration and no package-level registry.
- `GitLab` fingerprints hash `File:Line:Check:Message` with FNV-64a and leave
  `Hint` out, so a reworded hint does not churn GitLab's issue tracking.
  `GitHub` and `GitLab` fold the hint into the message text, and `GitHub`
  replaces newlines with spaces.
- `Text` prefixes `Repo:` only when `ShowRepo` is set and `Repo` is non-empty
  (ruling R41). `JSON` emits `repo` when it is non-empty. `GitHub` and
  `GitLab` drop `Repo` entirely, including from the GitLab fingerprint, so
  in a multi-repository build two diagnostics at the same `File` and `Line`
  in different repositories cannot be told apart in those formats.
- `Repo` empty means "the repository the command is standing in" (rulings R34
  and R41).
- Tests assert exact message strings. Substring checks are not enough.

## Side Effects
- None beyond writing to the `io.Writer` a caller passes to
  `Formatter.Write`. The package does no filesystem or network IO.

## Verification
- Run: `go test -race ./internal/diag/`
