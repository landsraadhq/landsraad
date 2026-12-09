# landsraad (CLI)

## Overview

`package main` for the `landsraad` binary: a cobra command tree (`main.go`)
that composes the pure pipeline stages under `internal/` and owns every
filesystem, process and socket touch the program makes. Stages return values
(`[]emit.File`, diagnostics, exit codes); this package reads with
`os.DirFS`, writes the returned files, fetches remote repositories before the
stages run, and maps results to exit codes.

## Interface

Subcommands (registered in `main`):

- `validate [root]` — `newValidateCmd` / `Validate`: parse and check the catalog; `--format auto|<diag formats>`, `--satellite`.
- `gen [root]` — `newGenCmd` / `Gen`: regenerate CODEOWNERS, alert routing and the Slack map; `--check` diffs in memory and fails on drift.
- `score [root]` — `newScoreCmd` / `Score`: score entities against `standards.yaml`; `--format text|json`, `--fail-on required|warn`, `--history`.
- `build [root]` — `newBuildCmd` / `Build`: render the static portal; `-o/--out` (default `dist`, resolved against the working directory, not the root), `--mermaid-src`, `--force`, `--allow-partial`, `--no-cache`.
- `serve [root]` — `newServeCmd` / `Serve`: build in memory and serve over HTTP; `--addr` (default `localhost:8080`), `--watch`, `--allow-partial`, `--mermaid-src`.
- `init [root]` — `newInitCmd` / `runInit`: scaffold the files from `scaffold.Files()` relative to `root` (default `.`); it does not call `findRoot`.
- `schema` — `newSchemaCmd`: print `schema.Raw` or `config.StandardsSchema`; `--kind service|standards`.
- `version` — prints `version()`.

Top-level symbols:

- `Version` — `-ldflags` stamp, default `"dev"`; `version`/`versionFrom`/`buildRevision` (`root.go`) pick stamp, then VCS revision (`dev-<rev>[-dirty]`), then a real module tag.
- Exit codes (`main.go`): `exitOK` 0, `exitUsage` 1, `exitValidation` 2, `exitScorecard` 3.
- `BuildOptions`, `Build` (`build.go`) — renders the portal from a root `fs.FS` and a `*workspace`; writes nothing and fetches no content. docs-fresh may still ask a host when a path last changed, through `opts.LastEdit` (ruling R35).
- `ScoreOptions`, `Score`, `computeScore`, `standardsFor`, `historyRow` (`score.go`).
- `workspace`, `openRepos`, `reposOptions`, `repoFailure`, `repoEditFailure`, `tokenFor`, `tokenVarName`, `loadReposFile` (`repos.go`) — multi-repo fetching into `catalog.Sources`.
- `loadCatalog`, `loadCatalogScoped`, `parseRepo`, `assemble`, `generateAll`, `artifacts` (`gen.go`) — shared catalog assembly.
- `writeSite`, `readManifest`, `writeManifest`, `safeManifestPath` (`manifest.go`) — the disk half of `build`.
- `blobCache`, `newBlobCache`, `safeBlobPath` (`blobcache.go`) — on-disk `fetch.Cache`; `cacheFor` (`build.go`) selects it or `fetch.NopCache`.
- `gitLastEdit` (`lastedit.go`, used by `score`) and `multiLastEdit` (`build.go`, used by `build` and `serve`) — the `scorecard.LastEditFunc` implementations. Tests use `noLastEdit` (`lastedit_test.go`), which never knows a date.
- `findRoot`, `reportDiagnostics` (`root.go`); `siteServer`, `newRebuild`, `watchDirs` (`serve.go`).

## Invariants

- `standardsFor`: an absent `standards.yaml` means `config.DefaultStandards()`, announced on stderr. A `standards.yaml` that exists but does not load, or loads with errors, makes `score` and `build` (and so `serve`) refuse with exit 2; it never falls back to the defaults.
- `loadReposFile` (build, serve) and `patternsFor` (validate, gen, score) agree on the entry marked `local: true` or the only entry. With several entries and none marked they deliberately differ (ruling R26): `patternsFor` assumes the first and warns `repos-local-assumed`; `loadReposFile` marks none local, so every entry is fetched (a configuration-only hub), and announces `repos-none-local` (info).
- `findRoot` requires the start path to exist as a directory, then walks up to the first of `repos.yaml`, `teams.yaml`, `.git`.
- `Build` returns files and an exit code only; `writeSite` is the disk half and `openRepos` (run beforehand) is the content-fetch half, so `serve --watch` rebuilds without re-fetching repositories. A rebuild still runs `Score` with `multiLastEdit`, so docs-fresh can ask a remote host; fetchers memoize successful answers per path, but not errors, so a failing host is asked again on every rebuild.
- In `Build`, `w.TakeLastEditFailures()` must run after `scorecard.Score` and before `render.Input` is built. The compiler does not enforce this order; `TestBuildReportsAHostThatCannotAnswerDocsFresh` (`build_test.go`) covers it.
- `Build` refuses (exit 2) to render a catalog with errors; a fetch failure is exit 1 unless `--allow-partial`, which stamps `partialBanner` into the site. Under `--allow-partial` it still exits 1 when every repository failed.
- Paths `cmd/` did not produce are checked before joining: `safeManifestPath` (non-absolute and `emit.ValidPath`) filters manifest lines in `readManifest` and every rendered path in `writeSite`; `safeBlobPath` accepts only 40- or 64-char hex shas.
- `writeSite` refuses a non-empty output directory that has no clean `.landsraad-manifest`, unless `--force`.
- `init` never overwrites an existing file (`runInit` skips it).

## Side Effects

- Disk writes: `writeSite` (output dir, prunes paths listed in the previous manifest, writes `.landsraad-manifest`); `Gen` writes artifacts under the root; `score` writes the files `Score` returns (history row); `runInit` writes scaffold files; `blobCache.Put` writes `<root>/.landsraad/cache/blobs/<sha[:2]>/<sha>` through a temp file.
- Network: `openRepos` fetches remote repositories via `internal/fetch`; `multiLastEdit` asks a remote host per path during `Score` (docs-fresh) and records failures on the workspace; `Serve` listens on `--addr` via `http.Server`.
- Processes: `gitLastEditUncached` runs `git -C <root> log -1 --format=%ct -- <path>`.
- Stderr: `openRepos` warns "no token found for <repo>" for each remote with no token.
- Environment: tokens from `LANDSRAAD_TOKEN_<REPO>` then `<HOSTKIND>_TOKEN` (`tokenFor`); `validate --format auto` reads `GITHUB_ACTIONS` / `GITLAB_CI`.
- `serve --watch` registers fsnotify watches on the local root and rebuilds after a 150 ms `debounce`.
- Commands call `os.Exit` with the stage's exit code.

## Verification

- Run: `go test -race ./cmd/landsraad/`
