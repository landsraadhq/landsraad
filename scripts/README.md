# scripts

## Overview

`check-rules.sh` is the lint-time enforcer for the project's architectural
rules. It applies to every contributor, whether or not they use the Claude
Code hooks in `.claude/hooks/`. Its patterns mirror those hooks. It uses
POSIX `sh`, `sed` and `grep`, including `grep -r`, `--include` and `--exclude`,
which are not POSIX but which BSD and GNU grep both support, so it runs on
macOS and on ubuntu CI.

## Interface

- `check-rules.sh`: takes no arguments. It runs as `sh scripts/check-rules.sh` from the repository root, because its grep paths (`internal`, `cmd`) are relative. `task lint` runs it after `go vet`, the gofmt check and `go mod tidy -diff`.
- `report()`: an internal helper that prints a rule message and the indented offending lines to stderr, then sets the failure status.

Checks, in order:

1. No `"os"` or `"os/*"` import in non-test `.go` files under `internal/`. Trailing comments and aliased or blank imports are matched.
2. No `sync.Once` use and no `func init()` in non-test `.go` files under `internal/`. Lines that are entirely a comment are dropped.
3. No `strings.Contains` against `.Message` or `.Hint` in `*_test.go` under `cmd/` and `internal/`.
4. No `"net/http"` or bare `"net"` import in non-test `.go` files under `internal/`, outside `internal/fetch/`.

## Invariants

- Check 2 fails closed on comments: a trailing `// sync.Once` after code is still flagged.
- The script as a whole does not fail closed on its inputs. Every `grep` runs with
  `2>/dev/null || true`, so a missing `internal`/`cmd` directory, or running it from
  the wrong directory, reports clean and exits 0.
- The patterns must stay in step with `.claude/hooks/*.py`.
- It does not check gofmt or vet. The Taskfile `lint` task runs those as separate commands.
- It does not cover the `//go:embed` package-var exemption. That rule bans only `sync.Once` and `init()`, not package-level vars.

## Side Effects

- Read-only. It writes findings to stderr and exits 0 if clean, 1 if any check matched.
  On failure it ends with the line "These rules are in CONTRIBUTING.md. They are not
  style preferences."

## Verification

- Run: `task lint`
