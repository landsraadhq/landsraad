# cmd

## Overview

Binary entry points. The only binary is `landsraad`. This is the one layer
allowed to touch the filesystem, run processes and listen on sockets. The
pipeline stages under `internal/` take `io/fs.FS` and `io.Writer` and return
values, and the commands here write those values out.

## Subdirectories & Boundaries

- landsraad: [./landsraad/README.md](./landsraad/README.md) - the CLI (`validate`, `gen`, `score`, `build`, `serve`, `init`, `schema`, `version`), with multi-repo fetching (`openRepos`), the blob cache, the build manifest (`writeSite`) and the last-edit callbacks. It owns the exit codes 0, 1, 2 and 3.
