# Code Review: Idea-inbox hardening batch

**Spec:** specs/004-idea-inbox-hardening/spec.md
**Branch:** 004-idea-inbox-hardening, base a6b5a4d
**Date:** 2026-12-22
**Reviewer:** Claude (speckit.spex-gates.review-code + spex-deep-review)
**Gate Outcome:** PASS (after fix round 3)

## Compliance Summary

**Overall score: 100% after the fix loop (29 of 29 functional requirements).**

The first reading judged every requirement as implemented, which let the deep review start. The deep review then found six requirements that were implemented but not met in every case: FR-002, FR-009, FR-010, FR-018, FR-019 and FR-020. Measured strictly, the score before the fixes was 79% (23 of 29). All six are fixed.

### Functional requirements

| Req | Implementation | Status |
|-----|----------------|--------|
| FR-001 phase markers, log started with the lock | `internal/build/log.go`, `internal/pipeline/build.go` | Compliant |
| FR-002 outcome and phase in the last marker | `Log.Finish`, `internal/build/redactpass.go` | Compliant after fix (an interrupt after pass 2 was logged as a success) |
| FR-003 phases before the lock on stderr | `internal/cli`, `internal/pipeline/probe.go` | Compliant |
| FR-004 push output line by line, redacted | `internal/redact/linewriter.go`, `internal/build/push.go`, `internal/engine/exec.go` | Compliant |
| FR-005 no credential in log or console | `LineWriter`, `Log.redactFrom` | Compliant |
| FR-006 verify before push | `buildLocked` in `internal/pipeline/build.go` | Compliant |
| FR-007 stall rule of the build skill | `skills/build/SKILL.md`, `skills/VERSION` 0.3.0 | Compliant |
| FR-008 scan inside archives | `internal/archive/archive.go`, `internal/build/redactpass.go` | Compliant |
| FR-009 limits | `archive.DefaultLimits`, `walker.charge` | Compliant after fix (Critical) |
| FR-010 `unscanned-archive` notice | `ArchiveProblem.Notice`, `run.scan` | Compliant after fix (parts of a file that no entry covers were silent) |
| FR-011 one way to stop commands | `internal/proc/proc.go` | Compliant |
| FR-012 parent death signal on Linux | `internal/proc/proc_linux.go` | Compliant (read and vetted for Linux; not run on this macOS host) |
| FR-013 macOS gap documented | `docs/guides/build.md` | Compliant |
| FR-014 probe cache cleaning | `internal/probe/prune.go` | Compliant |
| FR-015, FR-016 default platform and fallback | `internal/pipeline/platform.go`, `internal/cli/lock.go` | Compliant |
| FR-017 escaped control characters | `internal/safetext`, `plan.Notice`, `App.logf`, `table.row` | Compliant |
| FR-018 linked components | `internal/plan/links.go`, `internal/plan/delta.go` | Compliant after fix (a link that only passes through the home) |
| FR-019 links removed as root before installation | `internal/build/links.go`, `internal/plan/fragments.go` | Compliant after fix (a link to another planned link stayed) |
| FR-020 uv's Python directory | `internal/plan/uv.go` | Compliant after fix |
| FR-021 search path variables | `internal/probe/searchpath.go`, `internal/plan/searchpath.go` | Compliant |
| FR-022, FR-023 guide: empty values, remaining cases | `docs/guides/build.md` | Compliant |
| FR-024 check after installation | `pathScript`, `checkPaths` | Compliant, stricter than the text (see Spec deviations) |
| FR-025 separate build steps | `internal/build/*.go`, `internal/redact/mcp.go`, `internal/engine/enginetest` | Compliant |
| FR-026 one implementation per shared rule | `slices.Sorted(maps.Keys)`, `internal/binname`, `CheckResult.Bins` | Compliant |
| FR-027 restructuring changes no golden file | no golden file differs between ba80bdf~1 and 2cc5c4c | Compliant |
| FR-028 language of host tools, lockfile test | tests with `LC_ALL=C`, `tests/integration/core_test.go` | Compliant |
| FR-029 changelog, guides, references | `CHANGELOG.md`, `docs/` | Compliant |

NFR-001 to NFR-003 and the error handling table are met. NFR-004: the fixes of this review follow the workspace group on the branch, in commits of their own, so the general fixes have to be moved in front of that group before it is split off.

### Success criteria

SC-001 to SC-007 are covered by tests. SC-005 needs a Linux run, which CI has to provide. SC-008 was run with podman on 2026-12-22 (`TestWorkspaceLinksDoNotRun`, passed, no image left behind). SC-009 was checked on macOS only. SC-010 is a matter of closing issues after the merge.

### Spec deviations

1. **FR-024 (stricter):** the check in the stage also fails when a `PATH` directory in front of a binary leads into the overmount home, although the binary is not found there, and when `UV_PYTHON_INSTALL_DIR` leads there. Without this, the workspace could supply the binary with no error and no notice. The spec speaks only of the first hit. Proposal: add both cases to FR-024.
2. **FR-018, FR-019 (wider):** "resolves into the overmount home" includes a link that enters the home and leaves it again. Proposal: say so in FR-018.
3. **FR-010 (wider):** the reason `contains data outside its entries` is new. The data model lists it.

### Spec question

FR-010 names xz, zstd, 7z and rar. Other formats (ar and .deb, .Z, lz4, lzma, cab) pass without a notice. Extend the list, or name the gap in the guide?

## Deep Review Report

**Rounds:** 3
**Invocation:** ship pipeline (oversight never), autonomous fix loop

### Review agent summary

| Agent | Found | Fixed | Remaining | Status |
|-------|-------|-------|-----------|--------|
| Correctness | 10 | 7 | 3 | completed, repeated after rounds 1 and 2 |
| Architecture & Idioms | 8 | 5 | 3 | completed |
| Security | 11 | 11 | 0 | completed, repeated after round 1 |
| Production Readiness | 8 | 6 | 2 | completed |
| Test Quality | 14 | 12 | 2 | completed |
| Lead reviewer | 1 | 0 | 1 | completed |
| Goal Alignment | - | - | - | skipped (no pull request) |
| CodeRabbit (external) | - | - | - | skipped (disabled by flag) |
| Copilot (external) | - | - | - | skipped (disabled by flag) |
| Codex (external) | - | - | - | skipped (disabled by flag) |
| Test Suite (regression) | 0 | 0 | 0 | passed |

MVP: Test Quality (14 findings). The counts are per agent, so a finding of several agents counts more than once.

Goal alignment was skipped, because the branch has no pull request. CodeRabbit, Copilot and Codex did not run: `--no-external` was given at the ship invocation.

### Severity tally (merged, deduplicated)

| Severity | Found | Fixed | Remaining |
|----------|-------|-------|-----------|
| Critical | 2 | 2 | 0 |
| Important | 22 | 22 | 0 |
| Minor | 20 | 14 | 6 |
| Notable | 2 | - | 2 |

### Critical and Important findings (all fixed)

Group "general" stands for the themes before the workspace group, "workspace" for issues #22 to #24.

| Id | Severity | Group | Finding | Fix |
|----|----------|-------|---------|-----|
| 1 | Critical | general | A sparse entry of a compressed or nested tar expanded without a limit: 90 bytes became 1 GiB in memory, without a notice (`internal/archive/archive.go`, `tarContent`). | Holes count towards the limits. |
| 2 | Critical | general | Introduced in round 1 and found by the re-review: a zip whose local header claims a length beyond the file made the scan panic (`zipGaps`). | The offset is checked, and a test walks 60,000 mutated archives. |
| 3 | Important | general | The cost of a gzip file was its members times the zeros behind them. | The end of the data is computed once. |
| 4 | Important | general | A damaged zip behind other data and a zstd file that starts with a skippable frame gave no notice. | Both are reported. |
| 5 | Important | general | Zips in a row, data between a gzip and a zip, undeclared zip entries and tar padding were neither scanned nor reported. | They are walked or reported with `contains data outside its entries`. 1,000 real archives of this machine give no false notice. |
| 6 | Important | general | Round 2: the same gap between the entries and behind the end record of a zip. | Every gap is walked. |
| 7 | Important | general | The credential scan ignored an interrupt, for 11 seconds with a 24 MiB file. | The scan takes the context and returns at once. |
| 8 | Important | general | The time of the scan grew with the square of the findings, and with the nesting of YAML. | Binary search, an index of the findings, and text scan for large or deep YAML. |
| 9 | Important | general | Round 3: the depth guard for YAML missed list markers with two spaces. | The markers of each line are counted. |
| 10 | Important | general | The whole context was expanded and examined three times per build. | A file that did not change is not examined again. |
| 11 | Important | general | An interrupt after pass 2 was logged as `done: succeeded` and left the stage image behind. | The build ends as interrupted and removes the stage and the unscanned image. |
| 12 | Important | general | The error of a failed push could quote a credential that only several lines show, on the console and in the report. | The error quotes the section after it was checked as a whole. |
| 13 | Important | workspace | A link that enters the home and leaves it again, such as the python of a virtual environment, counted as harmless: no notice, and the planted file ran. | The probe records every step, and plan, removal and check judge each. |
| 14 | Important | workspace | A `PATH` directory that links into the home, in front of a binary, was not noticed. The same held for uv's directory. | The check in the stage fails. |
| 15 | Important | workspace | A home below a link (`/home -> /var/home`) never matched a resolved target. | The scripts compare with both paths. |
| 16 | Important | workspace | The removal kept a link that led to another planned link. | All links are judged before the first is removed. |
| 17 | Important | workspace | A `UV_PYTHON_INSTALL_DIR` with a trailing slash or a character that needs quoting was replaced, although it has to win. | Only relative values, values in the home and control characters are refused. |
| 18 | Important | general | No test ran the whole-section scan of a failed push. | `TestPushFailureHidesSecretsAcrossLines` |
| 19 | Important | general | No test pushed through a real process, so buffering would have passed. | `TestExecPushStreams` |
| 20 | Important | general | No test checked that build notices reach the report. | `TestBuildReportNamesUnscannedArchives` |
| 21 | Important | general | `cmd.Run()` instead of `proc.Run(cmd)` would lose the parent death signal unnoticed. | `TestOnlyProcStartsCommands` |
| 22 | Important | workspace | The session and sbin lookups of the check were untested. | `TestPathScriptSessionAndSbin` |
| 23 | Important | workspace | No test passed the real `PATH` order through `plan.Build`. | `TestBuildUsesTheImagePathOrder` |
| 24 | Important | workspace | No test checked that names from `provides` are probed. | `TestRequestForPassesProvides` |

The findings 1 to 17 were reproduced or measured before the fix, except that the threefold scan (10) was seen in the code and its cost extrapolated.

### Remaining findings (non-gating)

**Minor**

1. `internal/build/links.go` (`pathScript`) and `internal/plan/links.go` (`lookupOrders`) both compose the session lookup order. Fix: export one function from package plan.
2. `internal/build/links.go` (`_first`) and `internal/probe/script.go` (`_hits`) both walk a `PATH` in shell. Fix: one shared helper next to `shell.FollowLinks`, or a test that runs both on one tree.
3. `CLAUDE.md:59` still says that `engine/` holds the scripted fake, and does not list `archive`, `binname`, `proc`, `safetext` and `engine/enginetest`. Not changed here, because an agent may not edit that file on its own authority. Fix: update the project structure.
4. `internal/build/redactpass.go`, `internal/redact/redact.go`: a scan needs about seven times the expanded size of an archive in memory (715 MiB for 100 MiB). The build guide now says so. Fix: scan large entries in overlapping windows.
5. `internal/pipeline/platform.go:46-62`: when `podman info` hangs, sandcast can exit before the grace period ends, and nobody sends the kill. Fix: a shorter grace period for this query, and wait for it before the command ends.
6. Fixed after the review (bb4ee5e). `tests/integration/workspace_test.go:193-200` proves that uv's directory is writable, but does not run `uv python install` (User Story 5, scenario 4). Fix: install an interpreter in the session and look it up with `uv python find`.
7. Fixed after the review (63a1081). `internal/pipeline/pipeline.go:330`: no test checks the escaping of a profile override notice.
8. Fixed after the review (63a1081). `skills/build/SKILL.md:39` says that the two scan phases have limits of their own. They have none in time. Fix: say that they are bounded by size.
9. `internal/archive/archive.go` (`tar`): a credential in a header of a compressed tar is listed twice, because the raw and the decoded header are scanned together.

**Notable**

1. The plan does not yet see a `PATH` directory that is a link into the home. The build stops only after pass 1, for every component behind it. The probe could resolve the directories, and the plan could leave them out like the ones under the home. This is a design decision.
2. The probe cache format stays at 5, although the probe now records the steps of a link. Only machines that ran an earlier build of this branch hold entries without them; one `sandcast plan --no-cache` per base image renews them.

The deep-review skill asks for Notable findings in `brainstorm/idea-inbox.md`. That file is out of scope for this branch (spec, Out of Scope), so they are recorded here only.

### Commits of the fix loop

| Commit | Group |
|--------|-------|
| b9a947f fix(archive): bound sparse tar entries and report what no entry covers | general |
| 8bca568 fix(build): make the credential scan interruptible and linear | general |
| dfcc896 fix(build): quote a failed push from the checked part of the log | general |
| 9de408f test: cover streaming, build notices, grace periods and the empty check directory | general |
| 57d4bad fix(archive): survive wrong header lengths, walk every gap of a zip | general |
| 09dacfe fix(plan): keep every absolute uv directory outside the workspace | workspace (#23) |
| f3a1d8a fix(plan): judge every step of a link, and linked PATH directories | workspace (#22, #23) |
| 81ee0df fix(build): count YAML list markers whatever the space between them | general |

### After the review

The orchestrating session closed the minor findings 6, 7 and 8, added the stricter behavior to FR-010, FR-018 and FR-024 of the spec, and named the formats without a notice (deb, cab, lz4) in the build guide. It then moved the general fixes in front of the workspace group (NFR-004) without a change in the resulting files. The commit names in this report are those after the move. The workspace group starts at 8c1f9f1; everything up to 63a1081 stands alone.

### Test suite results

| When | Command | Result |
|------|---------|--------|
| during each round | focused `go test` runs of the changed packages, `golangci-lint run` | passed |
| after the workspace fixes | `TestWorkspaceLinksDoNotRun` (podman, mise 2026.10.4) | passed in 78 s, nothing left behind |
| after the last fix | `make verify` | exit 0, all packages passed, 0 lint issues |

After the move, the orchestrating session ran on the final code: all unit tests and the linter on macOS, both at the end of the branch and at the split point 63a1081; the tests of `internal/proc` on Linux in a container, including the one that kills the parent with SIGKILL; all 11 integration tests, one after another, with mise 2026.10.4 (581 s), all passed. The full unit suite did not run on Linux, and the gateway tests did not run.

### Post-fix spec coverage

All 29 functional requirements have an implementation after the fix loop. The fixes removed only `LineWriter.Err`, which had no caller, and helpers that were replaced.
