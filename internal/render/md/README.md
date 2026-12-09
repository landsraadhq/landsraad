# md

## Overview

landsraad's Markdown dialect, fixed by spec D2. It is goldmark GFM (tables,
task lists) plus footnotes, Chroma syntax highlighting, Mermaid diagram
passthrough, and one custom extension for MkDocs-style `!!! note`
admonitions. Tabs and snippet-includes are left out on purpose: the same files
must also render correctly on GitHub. `internal/render` uses this package for
every documentation page, runbook and documentation index.

## Interface

- `New() goldmark.Markdown`: a configured renderer value (GFM, `Footnote`,
  `Admonitions{}`, `Code{}`, `parser.WithAutoHeadingID()`). It is not package
  state, so two configurations can coexist.
- `Render(m goldmark.Markdown, source []byte, rewrite LinkRewriter) (Doc, error)`:
  strips front matter (`mdtext.StripFrontMatter`), parses once, and collects
  the title, headings and search text in a single AST walk. Relative link
  destinations are rewritten through `rewrite`, which may be nil.
- `Doc{HTML, Title, Headings, Text}`: `Title` is the first H1, or `""` when
  there is none (no invented fallback). `Text` is the search text, capped at
  `searchTextLimit` = 2000 runes (ruling R17).
- `Heading{Level, Text, ID}`: `ID` is the id goldmark assigned automatically,
  for deep links.
- `LinkRewriter func(dest string) string`: receives only non-empty relative
  link destinations (`ast.Link`). Empty, `#fragment`, `/absolute` and
  `scheme:` destinations (`https:`, `mailto:`) are never passed to it, and
  image destinations (`ast.Image`) are not rewritten at all.
- `ChromaCSS() ([]byte, error)`: the stylesheet for the token classes that
  `Code` emits. `internal/render` writes it as `assets/chroma.css`
  (ruling R14).
- `Admonitions`: goldmark extension (block parser at priority 799).
  `Admonition` is its AST node (`Class`, `Title`), and `KindAdmonition` is
  its node kind.
- `Code`: goldmark extension that replaces the fenced-code renderer
  (priority 1, ahead of goldmark's 100). It handles only fenced code blocks;
  indented code blocks keep goldmark's default renderer (no highlighting).

## Invariants

- goldmark runs **without** `html.WithUnsafe` (spec §14.1). Raw HTML in a
  document is escaped, never injected. `render.mdToHTML` in `../docs.go`
  relies on this for the only `template.HTML` cast in the codebase.
- The admonition class must match `[a-z]+` (`openRE`) because it is written
  unescaped into a `class=` attribute. Widening the pattern without adding
  escaping in `admonitionRenderer` creates a stored-XSS hole. The admonition
  title is always escaped with `util.EscapeHTML`.
- Admonitions can interrupt a paragraph. Their body is 4-space indented, and
  blank lines do not close the block. `!!!` inside a fenced code block stays
  literal.
- A ` ```mermaid ` fence is emitted as escaped `<pre class="mermaid">` and is
  never highlighted. An unknown language, or a lexer error, falls back to an
  escaped plain `<pre><code>` (ruling R15), so those never drop the code.
  A Chroma formatter error is different: it stops the walk, `Render` returns
  the error, and `internal/render` skips the whole document with
  `docs-render`.
- `chromaStyle` ("github") is the single style name shared by `ChromaCSS` and
  the code renderer, so the CSS and the class names cannot drift. An unknown
  name falls back to `styles.Fallback`.
- Fenced code is excluded from `Doc.Text`. Text is whitespace-normalised and
  cut on rune boundaries (`truncateRunes`), so the output is always valid
  UTF-8.
- `KindAdmonition` and `openRE` are package-level vars that are never mutated
  after initialisation.

## Side Effects

- None. These are pure functions over byte slices, with no filesystem, network
  or clock access. `Render` rewrites `ast.Link.Destination` in the AST it
  builds itself.

## Verification

- Run: `go test -race ./internal/render/md/`
