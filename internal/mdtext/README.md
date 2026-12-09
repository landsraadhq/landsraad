# mdtext

## Overview

Answers text-level questions about a Markdown document before any renderer is
involved. It exists so `internal/render/md` (which strips front matter before
rendering, ruling R55) and `internal/scorecard` (which asks whether a document
says anything) share one definition of front matter. Depending on this leaf
package instead of `internal/render/md` keeps stage 7 from importing stage 8
and goldmark.

Imported by `internal/render/md` and `internal/scorecard`.

## Interface

- `StripFrontMatter(source []byte) []byte`: removes a leading Hugo/Jekyll
  block opened by `---` (closed by `---` or `...`) or `+++` (closed by
  `+++`). Returns the input unchanged when there is no complete block.
- `BodyIsEmpty(data []byte) bool`: true when, after stripping front matter,
  only blank lines, headings (`#`) and HTML comment lines (`<!--`) remain.

## Invariants

- The opening delimiter must be the whole of line one (a UTF-8 BOM before it
  is tolerated) and a closing delimiter must appear. An unterminated `---` is
  a thematic break and is left alone. When unsure, it does not strip.
- Delimiter matching ignores CRLF line endings and trailing spaces or tabs.
- Front-matter values are discarded, never used (ruling R55).
- No dependencies beyond `bytes` and `strings`.

## Side Effects

- None. Pure functions.

## Verification

- Run: `go test -race ./internal/mdtext/`
