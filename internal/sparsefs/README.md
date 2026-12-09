# sparsefs

## Overview

Names the two answers a sparse filesystem (metadata fetched before content) can give
that a complete one cannot. It imports only `errors`, so pipeline stages can name the
sentinels without importing the transport (`internal/fetch`) and pulling `net/http`
into their dependencies. Single file: [errors.go](./errors.go).

## Interface

- `ErrNotFetched` — the path is in the listed tree, but its content was never
  requested. A bug in `cmd/`'s content planner, never a user mistake.
- `ErrNotListed` — no listing ever covered the path's directory. Also a planner bug.

Importers (non-test): `internal/fetch/fs.go` (re-exports both as
`fetch.ErrNotFetched` / `fetch.ErrNotListed`, the same values),
`internal/catalog/files.go`, `internal/render/docs.go`,
`internal/scorecard/hermetic.go`.

## Invariants

- Neither sentinel is, wraps, or aliases `fs.ErrNotExist`. "landsraad never looked"
  must not be reported as "your file is missing" (spec §14.1).
- The package imports nothing beyond `errors`. Adding an import of `internal/fetch`
  or `net/http` here defeats the reason it exists.
- `fetch.ErrNotFetched` and `sparsefs.ErrNotFetched` are one value, so `errors.Is`
  cannot tell them apart; do not redefine them in `internal/fetch`.

## Side Effects

- None. Two package-level `errors.New` values, never mutated.

## Verification

- No tests in this package. Run: `go build ./internal/sparsefs/ && go vet ./internal/sparsefs/`
- Behaviour is exercised by consumers: `go test -race ./internal/scorecard/ ./internal/fetch/`
