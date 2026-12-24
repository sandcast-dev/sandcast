# Implementation Plan: Idea-inbox hardening batch

**Branch**: `004-idea-inbox-hardening` | **Date**: 2026-12-22 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/004-idea-inbox-hardening/spec.md`

## Summary

Close the open hardening items of the idea inbox and issues #22 to #26 on one branch. The build run is first split into steps without a change in behavior. On top of that come phase markers, a streamed and redacted push log and verify before push, one helper for all host commands with a parent death signal on Linux, cache cleaning by age, the engine host as default platform, a scan inside archives, escaped control characters, and finally the workspace isolation rules for links, uv and search paths. Details and reasons are in [research.md](research.md).

## Technical Context

**Language/Version**: Go, version from `go.mod`

**Primary Dependencies**: standard library (`archive/zip`, `archive/tar`, `compress/gzip`, `compress/bzip2`, `os/exec`, `syscall`), cobra, goccy/go-yaml, testify. No new module.

**Storage**: files below `.sandcast/` and the user cache directory

**Testing**: `make verify` (unit tests and lint), `make test-integration` (podman), golden files with `UPDATE_GOLDEN=1`

**Target Platform**: the binary on Linux and macOS (amd64, arm64), images for `linux/amd64` and `linux/arm64`

**Project Type**: command-line tool with a skill bundle

**Performance Goals**: a pushed line is visible within one second (SC-002); a plan answered from the cache does no extra work except one `info` call to the engine when no platform is set

**Constraints**: byte-identical plans for identical inputs; no credential in log, report or image; plan and manifest schema version stay 1 (new plan fields are optional); no use of `make test-gateway`

**Scale/Scope**: about 15 packages, 29 functional requirements, 5 commit groups

## Constitution Check

| Principle | Check | Before | After design |
|---|---|---|---|
| I. Tests and documentation | Every group carries its tests, changelog entries and guide changes (FR-029). `docs/cli.md`, `docs/configuration.md`, `docs/guides/build.md`, `capture.md` and `cross-arch.md`, and README where it names the default platform. | PASS | PASS |
| II. Determinism | The engine's answer and archive notices never enter the plan (R-07, R-08). Links to remove and names to check are pure functions of the probe result. The probe cache cleaning does not change a result. | PASS | PASS |
| III. Upstream formats | Policy and profile formats are untouched. One read-write path is added to the image policy through the existing merge. | PASS | PASS |
| IV. No credentials | Archives are scanned, push output is redacted before it is written, error texts use redacted lines. Archives that cannot be opened are reported, as Roland decided. The raw engine output of the build passes is scanned after the build, as before. | PASS, with the accepted exception | PASS, with the accepted exception |
| V. Build and tool rules | Make targets only. `podman info` and `docker info` are already in use. The changed skills get the existing structure and snippet tests. | PASS | PASS |

## Project Structure

### Documentation (this feature)

```text
specs/004-idea-inbox-hardening/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── build-log.md     # markers, outcome line, push section
│   └── reports.md       # notices, report fields, plan fields, messages
├── checklists/requirements.md
└── tasks.md             # created by /speckit-tasks
```

### Source Code (repository root)

```text
internal/
├── archive/             # new: recognize and walk archives within limits
├── binname/             # new: the rule for a valid binary name
├── proc/                # new: host commands, cancel, parent death signal (linux and other files)
├── safetext/            # new: escape control characters
├── build/               # build.go split: context.go, stage.go, adapt.go, final.go, push.go, log.go; redactpass.go scans archives; links.go (05-links section, check after installation)
├── engine/              # exec.go uses proc, Push error without output; enginetest/ holds the test engine
├── pipeline/            # build.go: log, order verify then push; platform.go: default platform
├── plan/                # delta.go: linked binaries; plan.go: removed links, uv directory, search path rules, escaping
├── probe/               # script.go: dangling links, link fact, search path table; cache.go: prune, format 5
├── redact/              # mcp.go: Redactor moved from harness; linewriter.go
├── harness/             # thin adapter for the moved Redactor; git.go uses proc
├── capture/, gateway/, mise/   # use proc
├── cli/                 # default platform, build report notices, escaped log tail
└── manifest/, component/, profile/   # shared rules, SkeletonOptions as a parameter, CheckHash with the provides names
skills/                  # VERSION 0.3.0, build/SKILL.md, capture/SKILL.md
docs/                    # cli.md, configuration.md, guides/build.md, capture.md, cross-arch.md
specs/001-sandcast-standalone-build/spec.md   # FR-026a refers to FR-015
tests/integration/       # links, uv, search paths, lockfile test
```

**Structure Decision**: The existing layout stays. Four small leaf packages are added, each because at least two packages need the code and no existing package can hold it without an import cycle or a wrong owner.

## Commit Groups

| Group | Theme | Requirements | Stories |
|---|---|---|---|
| 1 | Structure and test robustness | FR-025 to FR-028 | US6 |
| 2 | Logs, push and verify | FR-001 to FR-007 | US1 |
| 3 | Processes and cache | FR-011 to FR-014 | US3 |
| 4 | Platform, archives, control characters | FR-008 to FR-010, FR-015 to FR-017 | US2, US4 |
| 5 | Workspace isolation | FR-018 to FR-024 | US5 |

`make verify` passes at the end of every group. Commit messages follow the conventional form of the repository and carry no AI attribution.

## Risks

| Risk | Answer |
|---|---|
| The refactoring changes behavior unnoticed | Group 1 may not touch golden files, and existing build tests stay as they are apart from import paths. |
| Existing projects fail with exit 2 after the platform or #22 change | Messages name the reason and the command that fixes it. The changelog lists both under changed defaults. |
| The scan of large marketplaces gets slow | Limits per archive and per scan. The quickstart measures a build context with many archives. |
| The check after installation fails a correct build | It is limited to hits that resolve into the home and to the primary binary of covered components, with sbin included. The integration tests cover package, mise and script components. |
| A shared engine with little memory | Integration tests run one at a time and only for the changed behavior. |

## Complexity Tracking

No violations that need a justification.
