# schema

## Overview

Validates YAML documents against a JSON Schema (draft 2020-12): catalog
files (`service.yaml`), and, through the same `Validator`, `standards.yaml`
(`internal/config`) and `.landsraad/checks` files (`internal/scorecard`,
`cmd/landsraad/validate.go`). A change to `Validate` affects all three. The schema embedded in the binary, [`service.schema.json`](./service.schema.json),
is the single source of truth for structure; validating against it instead of
with hand-written Go checks keeps the published schema and the tool's
behaviour from drifting apart.

Imported by `cmd/landsraad`, `internal/config`, `internal/scaffold` and
`internal/scorecard`.

## Interface

- `Raw []byte`: the embedded `service.schema.json` (`//go:embed`).
- `Validator`: one compiled schema.
- `New(schemaJSON []byte) (*Validator, error)`: compiles any schema document.
- `Default() (*Validator, error)`: compiles `Raw`.
- `(*Validator).Validate(repo, path string, data []byte, c *diag.Collector) bool`:
  true when valid; otherwise adds one `schema` diagnostic per leaf violation
  with the line of the offending field.

## Invariants

- `Raw` is the only package-level variable, allowed because `//go:embed`
  requires one; nothing mutates it. `internal/scaffold` writes it into user
  repositories at `landsraad init`, so editing `service.schema.json` is a
  one-way door.
- `Validator` is a value, not package state, so two schema versions can
  coexist and tests can supply their own.
- `format` is asserted (`AssertFormat`), so `"format": "date"` is enforced,
  not just advertised.
- Bytes that are not YAML produce no diagnostic here; that is
  `catalog.ParseFile`'s to report.
- YAML scalars without a JSON type (timestamps, binary, custom tags) and
  non-string mapping keys are re-tagged as strings before validation
  (`jsonTypes`), preserving the user's text. The `<<` merge key is left alone.
- `false`-schema leaves are reported as `at '<pointer>': unknown field
  '<name>'`, with a hint to remove the field or check for a typo; this
  mapping depends on the schema's `false` subschemas being
  `unevaluatedProperties` guards. When the whole document matches a `false`
  schema (empty instance location), the library's own text is kept with no
  hint. Format failures read `at '<pointer>': '<value>' is not a valid
  <format>`, with a `YYYY-MM-DD` hint for `date` only.
- A validator error that is not a `*jsonschema.ValidationError` becomes one
  `schema` diagnostic at line 1 carrying the raw error text.
- Diagnostic lines fall back to the nearest enclosing node, then to 1.

## Side Effects

- None beyond appending diagnostics to the passed `*diag.Collector`. No file
  or network access.

## Verification

- Run: `go test -race ./internal/schema/`
