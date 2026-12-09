# yamlerr

## Overview

Translates `gopkg.in/yaml.v3` decode failures into text in the vocabulary of the YAML
file being edited instead of Go type names (`field x not found in type config.Team`
becomes `unknown key "x" in <file>`). Knows nothing about diagnostics or any
particular file: callers supply nouns for their own types and phrase the result.
Single file: [yamlerr.go](./yamlerr.go).

## Interface

- `type Noun struct{ Singular, Plural string }` — what a YAML editor calls one Go type's values.
- `type Nouns map[string]Noun` — keyed by Go type as yaml.v3 prints it (`config.Repo`);
  `[]T` derives from `T`, Go primitives and `map[...]` are built in.
- `type Problem struct{ Line int; Message string; Translated bool }`.
- `Problems(file string, nouns Nouns, err error) []Problem` — one `Problem` per
  entry in a `*yaml.TypeError`; otherwise one `Problem` holding the raw error text.
- `Known(t string, nouns Nouns) bool` — whether a type has a noun; used by callers'
  `TestNounsCoverEveryFieldType` tests.
- `Line(err error) int` — line number from a yaml.v3 error string, default 1.

Callers (non-test): `internal/config/yamlerr.go`, `internal/catalog/nouns.go`,
`internal/catalog/parse.go`.

## Invariants

- `Problems` always returns at least one entry.
- `Translated == false` means `Message` is yaml.v3's raw text (e.g. a syntax error);
  the caller must wrap it in its own phrasing.
- A type mismatch quotes the offending value only when yaml.v3 did not truncate it
  (`truncated`: exactly 10 chars ending in `...`), so a message never misquotes the file.
- A type with no caller noun and no built-in falls back to "a value"; `Known` exists so
  callers fail a test rather than silently degrade.
- Diagnostic tests in this project assert exact message strings (project rule).

## Side Effects

- None. Pure functions; package-level compiled regexps are never mutated.

## Verification

- Run: `go test -race ./internal/yamlerr/`
