# Quickstart: validate the hardening batch

Prerequisites: podman 5, host mise, the binary from `make build`. No scenario pushes to a real registry or needs a gateway. Scenarios that build images run one at a time, and their images are removed afterwards.

## 1. All checks

```bash
make verify
```

Expected: all tests and the linter pass, also on a system whose language is not English.

## 2. Log and push order

Covered by unit tests with the test engine:

```bash
go test ./internal/build ./internal/pipeline ./internal/redact ./internal/cli
```

Expected: markers in the order of [contracts/build-log.md](contracts/build-log.md), a pushed line readable before the push ends, no planted credential in the log, no push after a failed check.

By hand, in a project with a small manifest:

```bash
sandcast build --verify
grep '^### sandcast' .sandcast/build/openshell/build.log
```

Expected: six phase markers and `### sandcast done: succeeded`.

## 3. Killed sandcast (Linux)

```bash
go test ./internal/proc
```

Expected on Linux: the test that kills the parent with SIGKILL sees the child end. On macOS that test is skipped. A cross-compiled test binary can run in a small container.

## 4. Cache cleaning

```bash
go test ./internal/probe -run Prune
```

Expected: older formats, old entries and old temporary files are gone. Newer formats, foreign files and link targets are untouched.

## 5. Default platform

```bash
go test ./internal/pipeline ./internal/cli -run Platform
sandcast lock && sandcast plan
```

Expected: both use the architecture that `podman info --format '{{.Host.Arch}}'` prints.

## 6. Archives

```bash
go test ./internal/archive ./internal/build
go test ./internal/build -run '^$' -bench RedactPassArchives
```

Expected: findings for planted credentials in zip, tar, gzip and bzip2 files up to three levels, notices for encrypted, damaged, unsupported and oversized archives. The benchmark for a build context with 200 archives finishes in a few seconds.

## 7. Workspace isolation

```bash
make build
go test -tags integration -count=1 -timeout 30m ./tests/integration/ -run 'Workspace|Lockfile'
```

Expected: planted files behind links, in uv's default directory and in search paths do not run in the simulated sessions, and the control of each case shows that they would run without the fix.
