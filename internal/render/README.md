# render

## Overview

Renders a validated, scored catalog into a static portal. This is spec §7's
stage 8, behind `landsraad build` and `landsraad serve`. `Site` is a pure
function: it returns every byte of the site as `[]emit.File`, and
`cmd/landsraad/build.go` builds the `Input` and writes the result. Because the
site is a value, `serve --watch` can rebuild it in memory.

## Interface

- `Site(in Input, c *diag.Collector) []emit.File`: the whole portal. It is a
  wrapper over `siteFrom(web fs.FS, ...)`, which takes the template
  filesystem as a parameter so tests can pass a broken one. It emits:
  - `index.html` (catalog)
  - `entity/<kind>/<name>/index.html`, plus docs pages under
    `entity/<kind>/<name>/docs/` (`.md` becomes `.html`). The docs index
    (`index.md`, else `_index.md`; `catalog.DocsIndex`) is inlined on the
    entity page instead and gets no `docs/index.html` (ruling R18).
  - `entity/<kind>/<name>/runbook.html`, for a `spec.runbook` outside
    `spec.docs`
  - `map/index.html`
  - `team/<slug>/index.html`
  - `scorecard/index.html`
  - `search-index.json`
  - `assets/*`
- `Input`: `Catalog`, `Graph`, `Teams`, `Scorecard`, `Standards`, `History`
  (scorecard-history.csv bytes, nil when absent), `HistoryUnreadable`,
  `Sources` (one `fs.FS` per repository, ruling R23), `Mermaid`,
  `GeneratedAt`, `Version`, `Notice` (degraded-mode banner shown on every
  page).
- `Mermaid{Src, Integrity, Data}`, plus `DefaultMermaidSrc` and
  `DefaultMermaidIntegrity` (the pinned CDN bundle and its SRI hash, ruling
  R13) and `LocalMermaidPath` (`assets/mermaid.min.js`, a sentinel meaning
  "serve `Data` from the site").
- URL helpers: `EntityURL`/`EntityPath(catalog.Ref)`, keyed on kind plus
  name; `TeamURL`/`TeamPath(slug)`; `Slug(s) (string, bool)`; and
  `TeamSlugs(*config.Teams, *diag.Collector) map[string]string`, which
  reports `team-url` errors for unusable or colliding slugs.
- Diagnostic check IDs: `team-url`, `template` (a template fails to compile
  or execute), `assets`, `search-index`, `docs-unreadable`, `docs-render`
  (all `SevError`); `docs-filename` and `history` (`SevWarn`; `history` skips
  one malformed `scorecard-history.csv` row).
- Search: `SearchIndexPath` (`search-index.json`) and `SearchEntry`, the JSON
  shape `web/static/search.js` reads.
- `SystemMapCap` = 60: above this many entities the system map renders as a
  table instead of a diagram (ruling R19).
- View models passed to templates: `Page`, `CatalogPage`/`CatalogRow`,
  `EntityView`, `RefLink`, `ResultView`, `Pair`, `DocPage`, `DocLink`,
  `RenderedDoc`, `MapPage`, `Edge`, `TeamView`, `ScorecardPage`, `CheckRow`,
  `TeamScoreRow`, `Trend`, `TrendPoint`.
- Subpackages and assets:
  - [./md/README.md](./md/README.md): the Markdown dialect
    (goldmark + admonitions + Chroma + Mermaid).
  - `web/`: the embedded templates and browser assets, documented in
    [Embedded web tree](#embedded-web-tree-web) below. It has no README of its
    own on purpose: `//go:embed web` embeds every file under it, and
    `assets()` publishes every file in `web/static`, so a README there would
    ship inside the binary and in every generated portal.

## Invariants

- No `os`, `os/*`, `net` or `net/http` import, and no `init()` or
  `sync.Once`. Documentation is read only through `in.Sources.For(e)`, which
  returns an `fs.FS`, and templates are read through the `web fs.FS`
  parameter. The one package-level embed is `webFS` (`//go:embed web`,
  `assets.go`). `scorecardTiers` is a package-level array so that every read
  gets a copy.
- `Render` itself never aborts: `renderPage` and `templateCompileError` add
  `SevError` diagnostics, skip the page and carry on. Those errors still fail
  `landsraad build`, which refuses to write a site from a collector holding
  errors (see the end of this item). A template
  that fails to compile drops every page it serves, not one: if `entity.html`
  or `doc.html` fails, `entityPages` returns nothing, so every entity page,
  docs page and docs search entry is missing. The only
  `SevWarn` page skip is `docs-filename`, used when `emit.ValidPath` rejects
  a docs page path. The caller (`build.go`) refuses to write a site when the
  collector holds errors.
- No dangling links. Nav and search entries are added only after the page
  they point to was emitted. `RunbookURL` and `OwnerURL` are empty rather
  than pointing at a page that was never generated. The system map is the
  exception: its edges link `EntityURL(to)` with no catalog lookup
  (`systemGraph`). That is safe only because `build` assembles the catalog
  with `catalog.FullCatalog`, where a dangling reference is already an error.
- Different states must render differently (spec §12). These pairs are kept
  apart:
  - `Score *float64` nil means "not scored", which is not 0%. `pct` takes a
    pointer for this reason.
  - `History` nil, `History` empty, and `HistoryUnreadable` are three
    different states.
  - `DocsUnreadable` and `RunbookUnreadable` are not the same as the field
    being unset.
- No href uses a leading `/`, so the portal works when hosted under a
  sub-path (ruling R12). Site-level links go through `Page.Root` (`rootRel`).
  Links inside an entity's documentation are page-relative on purpose: the
  runbook link and doc-nav (`DocLink.URL`, `RunbookURL`) are relative to the
  entity page, and `.md` links inside rendered Markdown are rewritten by
  `docLinker.rewrite` via `relativeURL`.
- The one `template.HTML` cast is `mdToHTML`. It is valid only for bytes that
  went through `md.Render` (goldmark without `WithUnsafe`).
- Mermaid labels are not escaped. `node` relies on the schema's entity-name
  pattern, so widening that pattern requires escaping here.
- Output is deterministic. Rows, assets and search entries are sorted. The
  `GeneratedAt` footer is printed at minute precision in UTC. `TeamSlugs`
  resolves collisions in `config.Teams.Names()` order.
- `templateSet` parses `base.html` plus exactly one page template per set.
- The search index has one entry per URL. The hoisted docs index merges into
  its entity's entry, and `Headings` is always `[]`, never `null` or absent.

## Side Effects

- None outside the returned values. No filesystem writes, clock reads or
  network calls: `GeneratedAt` is supplied by the caller, and Mermaid bytes are
  read by `cmd/`. Reads go only through the injected `fs.FS` values. All
  problems are reported by appending to the caller's `*diag.Collector`.
- The generated HTML makes the reader's browser load the Mermaid bundle from
  `Mermaid.Src`, a CDN by default, and fetch `search-index.json` and
  `runtime.json` (see `web/static`).

## Embedded web tree (`web/`)

`//go:embed web` (`assets.go`) puts this tree in `webFS`. It lives under
`internal/render` because `go:embed` patterns cannot contain `..`, and a
root-level `package web` would be a public import path (ruling R10). The paths
`web/templates/...` and `web/static` are fixed strings in `assets.go`, so
renaming either breaks rendering.

### `web/templates/`

`html/template` files: `base.html` plus one page template each
(`catalog.html`, `entity.html`, `doc.html`, `map.html`, `team.html`,
`scorecard.html`). `templateSet` parses `base.html` with exactly one page
template per set, because every page file defines `content` and a shared set
would keep only the last one parsed. Helpers come from `funcs`: `lower`,
`pct`, `mul`.

### `web/static/`

`assets()` copies every regular file here to `assets/<name>` in the site:
adding a file publishes it with no Go change, so keep non-asset files out of
this directory. `web/templates/base.html` loads the stylesheets and scripts on
every page, prefixed with `{{.Root}}`.

| File | Role | DOM / data contract |
|---|---|---|
| `style.css` | Site stylesheet (CSS custom properties `--fg`, `--accent`, `--bad`, ...; `.status-*` classes per scorecard status; `.admonition`) | Class names emitted by the templates and by `./md` (`admonition`, `admonition-title`) |
| `catalog.js` | Client-side filter and sort for the catalog table | `#catalog` table, `#filters` with `select[data-filter]`, `#shown` counter (its text is rewritten to the visible row count); `th[data-sort]` (`number` reads the cell's `data-value`; the script adds class `sortable`), row `data-<filter>` attributes (`data-tags` is space-separated) |
| `search.js` | Client-side search over the build-time index | `#q` input, `#results` list; result items use classes `result-note` and `result-kind`; fetches `<root>search-index.json` (`render.SearchIndexPath`); `data-root` on its `<script>` tag |
| `mermaid.js` | Initialises Mermaid in strict mode, or degrades | `pre.mermaid` blocks (emitted by `./md/code.go`); `window.mermaid` from the bundle `base.html` loads first; the fallback wrapper has class `mermaid-unavailable` |
| `runtime.js` | Optional runtime badge | `.runtime[data-ref]` elements, which get class `runtime-known` on success; fetches `<root>runtime.json`; `data-root` on its `<script>` tag |

`chroma.css` and a local `mermaid.min.js` are also served under `assets/`, but
they are generated by `internal/render` (`md.ChromaCSS`, `Input.Mermaid.Data`).
They are not files in this directory.

#### Invariants

- Every script is an IIFE that returns early when its DOM anchors are absent,
  so it is safe on any page.
- The portal must work without JavaScript. The catalog rows and filter options
  are rendered server-side. `catalog.js` only hides and reorders rows.
- Search results are written with `textContent`, never `innerHTML`. The index
  JSON carries unescaped Markdown-derived text (`search.js` `render`).
- Degraded states must be visible, never blank (spec §12):
  - `search.js` shows "Search is unavailable: search-index.json did not load."
    when the index fetch fails. It memoises the in-flight fetch in `pending`.
  - `mermaid.js` replaces each diagram with a "diagram not rendered" note and
    keeps the source in a `<details>`.
  - `runtime.js` only overwrites the server-rendered "runtime unknown" text
    after a successful fetch.
- Mermaid is initialised with `securityLevel: 'strict'` (spec §14.1).
- `catalog.js` sorts empty `data-value` cells last in both directions. An
  unscored entity or one without a tier is absent from the ordering, not zero.
- Tag filtering matches whole tokens: `go` does not match `golang`.
- The scripts target evergreen browsers and need `fetch`, `Promise`,
  `document.currentScript` and `Element.replaceWith`. The ES5-style syntax is
  house style, not an IE11 compatibility promise (see the `webFS` comment in
  `assets.go`).

#### Side Effects

- Browser only. `search.js` fetches `search-index.json` on the first input.
  `runtime.js` fetches `runtime.json` with `cache: 'no-store'`. v1 never
  produces that file, so this fetch fails on purpose and the badge stays
  "runtime unknown".
- `catalog.js` changes `hidden`, row order, `aria-sort` and `tabIndex` in the
  page's DOM. No storage, cookies or third-party requests. The Mermaid bundle
  itself is loaded by `base.html`, not by these scripts.

No JavaScript test runner is configured; check browser behaviour with
`landsraad serve`.

## Verification

- Run: `go test -race ./internal/render/...`
- `golden_test.go` compares output against files in `testdata/`. Regenerate
  them with `go test ./internal/render/ -update` and review the diff.
