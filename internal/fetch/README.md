# fetch

## Overview

Turns a remote repository on GitHub or GitLab into an `io/fs.FS` (`*FS`) whose
metadata (tree listing) arrives before its content (blobs). It is the only
package under `internal/` that imports `net/http`. `cmd/landsraad` drives it in
phases (ruling R25): every content request happens before stage 1 or between
stages 1 and 3, so pipeline stages only ever see in-memory bytes. The one
in-stage request path is `LastEdit`, reached by `docs-fresh` during `Score`
(stage 7) through the injected `scorecard.LastEditFunc`, not an import
(ruling R35).

Imported only by `cmd/landsraad` in non-test code. Four test files import it
to build in-memory repositories: `internal/catalog/files_test.go`,
`internal/render/docs_test.go`, `internal/scorecard/ingest_test.go` and
`internal/scorecard/hermetic_test.go`.

## Interface

- `Repo`, `ParseRepo(rawURL, ref)`: split a repository URL into `Host`,
  `Owner` (everything before the last segment, so nested GitLab groups work)
  and `Slug`; a trailing `.git` is stripped. Empty `Ref` means "ask the host
  for its default branch".
- `Fetcher` interface: `Open(ctx, patterns)`, `Expand(ctx, f, dirs)`,
  `Fetch(ctx, f, paths)`, `LastEdit(ctx, path) (time.Time, ok, error)`.
  Implemented by `*GitHub` (`NewGitHub`, `GitHubBaseURL`) and `*GitLab`
  (`NewGitLab`, `GitLabBaseURL`).
- `Client`, `ClientOptions`, `NewClient`: one authenticated host API.
  `Client.Get(ctx, endpoint, query, accept)` is the only request primitive.
- Errors: `StatusError` (status, method, path-only endpoint, truncated body,
  `RetryAfter`, `RateRemaining`, `RateReset`), `IsNotFound`,
  `IsUnauthorized`, `IsRateLimited`, `FetchError` (every failed path, sorted,
  plus the first path's error; `Unwrap`s to it). If the context is cancelled,
  paths never dispatched to a worker are included too, with `ctx.Err()` as
  their error.
- `FS` (`NewFS`, `FromEntries`, `AddDir`, `Put`, `Entries`, `Listed`, `Stat`,
  `Open`, `ReadDir`), `Entry` (`Path`, `SHA`, `Size`, `Dir`).
- `ErrNotFetched`, `ErrNotListed`: aliases of the same values in
  `internal/sparsefs`, so stages can recognise them without importing this
  package.
- `Cache` interface (`Get(sha)`, `Put(sha, data)`), implemented in `cmd/`;
  `NopCache` for `--no-cache` and tests.

## Invariants

- No `os` or `os/*` import; the blob cache is the `Cache` interface so disk
  writes stay in `cmd/`.
- `ClientOptions` injects everything (HTTP client, base URL, token, auth
  header/prefix, `Headers` set on every request, `Sleep`, `Now`); no package-level client or token, so several
  hosts and tokens coexist in one process. Unset `HTTP` defaults to a 30 s
  timeout client; unset `Sleep`/`Now` default to `time.Sleep`/`time.Now`.
- `*FS` gives three answers, not two: present, `fs.ErrNotExist` (an enclosing
  listed directory proves absence), or `ErrNotListed` (nothing ever enumerated
  the path's directory). `listed` is only ever set by a real listing:
  `NewFS` marks nothing, `FromEntries` (complete listings only) marks the root,
  every directory entry and every parent, `AddDir` marks only its own directory (ruling R45).
  `AddDir` also creates a directory `Entry` for `dir` and each ancestor that
  lacks one, so `fs.Stat` works on them, without marking those ancestors
  listed.
- Opening a listed file whose blob was never fetched returns `ErrNotFetched`,
  never `ErrNotExist`. Both errors indicate a `cmd/` planner bug.
- `*FS` is not safe for concurrent mutation. `AddDir`/`Put` must run on one
  goroutine; `fetchBlobs` funnels every `Put` through its collector goroutine,
  and callers must serialize `Expand` calls on the same `*FS`.
- `Cache.Get`/`Put` must be goroutine-safe, including concurrent `Put`s of the
  same sha. A cache miss or `Put` error is never fatal.
- Blobs are verified against their git SHA-1 object id (`verifyBlob`); a
  corrupt cache entry is refetched and overwritten. Any id that is not 40
  characters, such as a 64-char SHA-256 id, is not verified.
- `Fetch` of a path not in the listing is an error.
- `Client.Get` makes at most `maxAttempts` (3) attempts in total, so at most
  two retries, only for 5xx, rate limits (429, or 403 with
  `X-RateLimit-Remaining: 0`) and transport errors. The waits are 1 s then
  2 s, replaced by the host's `Retry-After` when it sends one. Never retried:
  404, 401, other 403s, context cancellation/deadline, and responses over
  `maxResponseBytes` (64 MB, `errTooLarge`). `tooEarlyToRetry` gives up on a
  spent rate limit when even the last attempt, made after the sum of every
  remaining backoff, would land before `X-RateLimit-Reset` (ruling R44). It
  never gives up when the host sent `Retry-After`, or when the reset header
  was missing or unreadable.
- The token never reaches a user: `StatusError.Endpoint` is path-only, bodies
  are redacted and truncated to 200 characters (`summarise`), and transport
  errors are redacted while keeping the error chain (`redactedError`).
- Submodule rows (`commit`) are not listed as files, on either host.
- Only GitHub fills in `Entry.Size`; GitLab tree rows carry no size, so every
  GitLab entry has `Size` 0.
- `Fetch` treats a `parallel` below 1 as 1.
- `*GitHub` and `*GitLab` guard the lazily resolved `ref` and the memoized
  `LastEdit` answers (`edits`) with `mu`; `*GitHub` also guards `shas`.

## Side Effects

- Network (HTTP GET only), authenticated with `Authorization: Bearer <token>`
  (GitHub) or `PRIVATE-TOKEN: <token>` (GitLab):
  - GitHub (`https://api.github.com`, or `<host>/api/v3` for Enterprise):
    `GET /repos/{owner}/{slug}` (default branch, only when no `ref`),
    `/git/trees/{ref}?recursive=1`, `/git/trees/{sha}` (non-recursive descent
    when the recursive listing is truncated, ruling R28),
    `/git/blobs/{sha}` with `Accept: application/vnd.github.raw+json`,
    `/commits?path=&per_page=1&sha=` (`LastEdit`).
  - GitLab (`<host>/api/v4`, project id is the URL-encoded `owner/slug`):
    `GET /projects/{id}` (default branch, only when no `ref`),
    `/repository/tree` with `ref`, `page` and `per_page=100` (optionally
    `recursive`, `path`), following `X-Next-Page` (a non-numeric value is an
    error), `/repository/blobs/{sha}/raw`,
    `/repository/commits?path=&ref_name=&per_page=1` (`LastEdit`).
- What `Open` and `Expand` list:
  - GitHub `Open`: one recursive listing. Only if it is truncated does the
    fallback walk list the root and descend per pattern. Patterns may mix
    literal segments with `*?[` wildcard segments; `**` is deliberately not
    supported, and a pattern matching nothing is not an error.
  - GitLab `Open`: with no patterns, or any pattern whose first segment is
    empty, `.` or a wildcard, one recursive listing of the whole repository.
    Otherwise it lists the root non-recursively, then for each literal
    prefix (shallowest first) lists each ancestor one level at a time and the
    prefix itself recursively, unless everything beneath it is already
    listed. A non-recursive listing drops rows that are not direct children
    of the listed directory, so a deeper directory is never wrongly marked
    listed.
  - `Expand` reaches each directory the same way. A directory that no
    listing of its parent shows costs no request and no error; later reads
    return `fs.ErrNotExist` or `ErrNotListed`, as the nearest listed
    ancestor decides. On GitLab, a 404 for a directory
    some listing did show is an error that fails the whole repository.
- Concurrency: `Fetch` runs up to `parallel` worker goroutines; the retry
  path sleeps through the injected `Sleep`.
- Mutates the `*FS` passed in (`AddDir`, `Put`) and calls `Cache.Put`.
- `LastEdit` results and the resolved ref are memoized per adapter instance.

## Verification

- Run: `go test -race ./internal/fetch/` (some concurrency tests fail only
  under `-race`).
