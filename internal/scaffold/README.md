# scaffold

## Overview

Holds what `landsraad init` writes into a fresh repository, as values rather
than filesystem calls. `cmd/landsraad` runs the single write loop. Everything
returned lands in a user's repository, so changing it is a one-way door.

Imported only by `cmd/landsraad`.

## Interface

- `Files() []emit.File`: the starter catalog, in creation order:
  1. `.gitignore` (ignores `.landsraad/cache/`, the blob cache from ruling R27)
  2. `teams.yaml` (one `team-example`)
  3. `repos.yaml` (one placeholder repo with `paths: [services/*, workers/*, libs/*]`)
  4. `schema/service.schema.json` (the bytes of `schema.Raw`)
  5. `services/example/service.yaml` (a `Service` whose yaml-language-server
     modeline points at `../../schema/service.schema.json`)

## Invariants

- Every returned file is valid on the first run: `landsraad validate` must
  pass immediately after `init`. The check runs in memory because `Files` is
  pure.
- `schema/service.schema.json` is the binary's embedded `schema.Raw`
  (`internal/schema`), so the published schema and the validator never
  diverge.
- No `os` import and no package state.

## Side Effects

- None in this package. `cmd/landsraad` writes the files.

## Verification

- Run: `go test -race ./internal/scaffold/`
