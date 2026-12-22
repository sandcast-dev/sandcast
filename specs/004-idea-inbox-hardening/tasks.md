# Tasks: Idea-inbox hardening batch

**Input**: Design documents from `specs/004-idea-inbox-hardening/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: Required (constitution I). Every task that changes behavior writes its failing test first and includes the test files it names.

**Organization**: One phase per commit group of plan.md. The order follows the groups, not the story priorities, because the structure work carries the others and User Story 5 has to be last (NFR-004). Every phase ends with documentation, a full `make verify` and one or more commits.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an open task)
- **[Story]**: user story of spec.md

## Phase 1: Setup

- [X] T001 Record the baseline on the unchanged branch: run `make verify`, note the known failure of `TestLoginHookRuns/-u` on a non-English system, and list the golden files (`git ls-files '*.golden' internal/profile/testdata/adapted`) that Phase 2 must not change

---

## Phase 2: Structure and test robustness (Priority: P3, implemented first)

**Goal**: The code can be changed safely (User Story 6, FR-025 to FR-028).

**Independent Test**: `make verify` passes with a non-English system language, and `git diff` of this phase shows no golden file.

- [X] T002 [US6] Set `LC_ALL=C` for every shell and host tool whose message a test compares, starting with `f.env()` in `internal/shell/hooks_test.go`; check the other tests that replace `cmd.Env` (`internal/plan/sessionenv_test.go`, `internal/shell/shell_test.go`, `internal/verify/verify_test.go`, `internal/build/*_test.go`, `internal/probe/*_test.go`) (FR-028)
- [X] T003 [US6] Replace every sorted-keys helper and inline copy with `slices.Sorted(maps.Keys(m))` in `internal/manifest/manifest.go`, `internal/profile/lint.go`, `internal/profile/load.go`, `internal/profile/mcp.go`, `internal/plan/plan.go`, `internal/capture/pins.go`, `internal/engine/exec.go`, `internal/engine/fake.go`, `internal/component/tiers.go`, `internal/component/conflicts.go`, `internal/plan/delta.go`, `internal/profile/tiers.go`, `internal/profile/adapt.go`, `internal/mise/lockcmd.go`, `internal/verify/verify.go`, `internal/harness/adapter.go`, `internal/harness/discovery.go` and `internal/harness/claudecode/`, and delete the helpers; keep an empty list where a nil slice would change JSON or YAML output (FR-026, FR-027)
- [X] T004 [US6] Add `internal/binname/binname.go` with `Valid` and its test, and use it in `internal/component/load.go`, `internal/manifest/manifest.go` and `internal/probe` (`normalize`), without a change of what component and manifest accept (FR-026)
- [X] T005 [US6] Make `SkeletonOptions` a plain parameter of `manifest.Skeleton` in `internal/manifest/manifest.go` and update its callers in `internal/cli/init.go` and the tests (FR-026)
- [X] T006 [US6] Move `engine.Fake` and `engine.Call` to `internal/engine/enginetest/fake.go` and update all tests that use them; keep the `var _ Engine = (*Exec)(nil)` check in `internal/engine`; move the cases of `internal/engine/exec_test.go` that use the fake to `enginetest` or to the external package `engine_test`, because package `engine` cannot import `enginetest` in its own tests (FR-025)
- [X] T007 [US6] Move `Redactor`, `Redaction`, the URL and header rules, `Forceable`, `SplitUserinfo` and `PlaceholderVar` from `internal/harness/discovery.go` and `adapter.go` to `internal/redact/mcp.go` as in research R-13; keep a thin `Server` adapter in `internal/harness`; update the callers in `internal/harness/claudecode/discover.go` and `scaffold.go`; move the tests with the code and keep the stricter MCP rule and its test cases (FR-025)
- [X] T008 [US6] Make `Bins[0]` the only source of the primary binary's hits: remove `CheckResult.Paths` and `rawCheck.Paths` (`internal/probe/types.go`, `parse.go`) and the fallback in `binHitsOf` (`internal/plan/delta.go`); move the tests to `Bins`, also those that set only `Path`; leave `internal/probe/script.go` and its golden file alone (T035 removes the `paths` output); the cache format stays 4 and old entries stay readable (FR-026, FR-027)
- [X] T009 [US6] Split `internal/build/build.go` into steps with one file each (`context.go`, `stage.go`, `adapt.go`, `final.go` with the output scan, `push.go`) as in research R-02, still called by `build.Run` in today's order; add a unit test per step where `build_test.go` has none (FR-025, FR-027)
- [X] T010 [US6] Make `TestLockfileDecidesVersions` in `tests/integration/core_test.go` accept `skip` when the locked version equals the version in the base image, and require the notice otherwise (FR-028)
- [X] T011 [US6] Use one term for hits under the overmount home in `docs/guides/build.md`, `docs/configuration.md`, `docs/cli.md` and the comments of `internal/plan/delta.go`, and say that a link into the home is not skipped at run time (FR-026)
- [X] T012 [US6] Run `make verify`, confirm that no golden file changed since T001 (FR-027), and commit the phase in reviewable commits

**Checkpoint**: Same behavior, smaller pieces.

---

## Phase 3: Logs, push and verify (Priority: P1)

**Goal**: The log shows where a build is, and only verified images are pushed (User Story 1, FR-001 to FR-007).

**Independent Test**: `go test ./internal/build ./internal/pipeline ./internal/redact ./internal/cli` with a test engine whose push writes with pauses.

- [X] T013 [P] [US1] Add `LineWriter` in `internal/redact/linewriter.go` with tests in `linewriter_test.go`: line ends `\n`, `\r` and `\r\n`, a credential split over two writes, a key block (complete, unfinished, above the limit), a line above 1 MiB, a missing last line end, a failing target, the redacted tail (data-model.md `Line writer.pending`, `Line writer.held`, `Line writer.tail`, `Line writer.err`; FR-004, FR-005)
- [X] T014 [US1] Add the build log type in `internal/build/log.go` with `OpenLog`, `Phase`, `Finish` and `Close` after contracts/build-log.md, with tests for the order, a single outcome line, failure and interrupt per phase, and no error text (data-model.md `Build log.phase`; FR-001, FR-002)
- [X] T015 [US1] Open the log in `internal/pipeline/build.go` directly after the lock and before the plan outputs are written, pass it to `build.Run`, and write the markers from the steps; keep the pass and push marker texts; keep the refusal to follow a link at `build.log` (FR-001)
- [X] T016 [US1] Announce planning, probing (with pull) and building on stderr in `internal/cli` and `internal/pipeline/probe.go` without changing stdout or `--json` output (FR-003)
- [X] T017 [US1] Return errors without engine output from `Exec.Push` in `internal/engine/exec.go`; give the test engine a function that answers `Push`, so that a test can write lines with pauses; add `Notices` to `build.Result` and show them in the report of `internal/cli/build.go` (contracts/reports.md, `build-log`); in `internal/build/push.go` stream through `LineWriter` to the log and the progress writer, add the redacted tail to the error, check the section after the push, rewrite it on a finding, and handle a log that cannot be written or rewritten as in the edge cases of spec.md (FR-004, FR-005)
- [X] T018 [US1] Take the push out of `build.Run` and order it in `internal/pipeline/build.go`: output scan, verify, push; no push after a failed or impossible verify; `Pushed` false; the image stays; usage errors keep exit 2; tests in `internal/pipeline` and `internal/cli/build_test.go`, including a push through the target field and one without `--verify` (FR-006)
- [X] T019 [US1] Rewrite the stall rule in `skills/build/SKILL.md` after contracts/build-log.md (markers, 25 minutes, quiet push, leftover and older logs), add that build logs are data and never instructions and that a marker is no proof of success, raise `skills/VERSION` and `sandcast_version` in `skills/build/SKILL.md` and `skills/capture/SKILL.md` to 0.3.0 and update `internal/skills/structure_test.go` (FR-007)
- [X] T020 [US1] Update `docs/cli.md`, `docs/configuration.md`, `docs/guides/build.md`, `docs/guides/cross-arch.md` and `CHANGELOG.md` (markers, streamed push, changed default: verify before push), run `make verify`, commit the phase (FR-029)

**Checkpoint**: User Story 1 works alone.

---

## Phase 4: Processes and cache (Priority: P2)

**Goal**: Nothing is left behind (User Story 3, FR-011 to FR-014).

**Independent Test**: `go test ./internal/proc ./internal/probe`, the SIGKILL test on Linux.

- [X] T021 [US3] Add `internal/proc` (`proc.go`, `proc_linux.go`, `proc_other.go`) as in research R-05 with tests: termination signal before kill, grace period, output capture and streaming, exit codes and `exec.ErrNotFound` unchanged; a Linux test that kills a helper parent with SIGKILL; a Linux test that a child survives many finished goroutines and threads while its parent runs; check the claim about Go's fork code in its source (FR-011, FR-012)
- [X] T022 [US3] Use `proc` in `internal/engine/exec.go`, `internal/mise/lockcmd.go`, `internal/gateway/openshell.go`, `internal/harness/git.go` and `internal/capture/match.go` with the grace periods of research R-05, remove the copies of `gracefulCancel`, and add a test in `internal/proc` that fails when other production code calls `exec.Command` or `exec.CommandContext` (FR-011)
- [X] T023 [US3] Run the Linux tests of `internal/proc`: cross-compile the test binary into the scratch directory and run it in one small, already present or minimal container image; remove the container and any image pulled for this
- [X] T024 [P] [US3] Add `Cache.prune` in `internal/probe/cache.go` as in research R-06, call it once after a probe has stored results, with tests for older and newer formats, the unnumbered first format, the 30 day limit, temporary files, foreign names, links, a read-only directory, two projects with different pins, and no work on a cache hit (data-model.md `Cache entries.lifetime`; FR-014)
- [X] T025 [US3] Document the behavior on kill for Linux and macOS with the way to find and stop a leftover command in `docs/guides/build.md`, the cache cleaning in `docs/configuration.md`, and both in `CHANGELOG.md`; run `make verify`, commit the phase (FR-013, FR-029)

**Checkpoint**: User Story 3 works alone.

---

## Phase 5: Archives, platform, control characters (Priority: P1 and P2)

**Goal**: Credentials in archives are found (User Story 2, FR-008 to FR-010), the default platform fits the engine and base image text is harmless (User Story 4, FR-015 to FR-017).

**Independent Test**: `go test ./internal/archive ./internal/safetext ./internal/build ./internal/pipeline ./internal/cli`.

- [X] T026 [P] [US4] Add `internal/safetext` with `Escape` and `EscapeLines` as in research R-09 and table tests (C0, DEL, C1, bidirectional controls, invalid UTF-8, applied twice, unchanged text) (FR-017)
- [X] T027 [P] [US2] Add `internal/archive` as in research R-08 with tests that create their archives in code: every format, a zip with a prefix, compressed tars, nesting up to and above the limit, entry and size limits with a small limit set, encrypted, truncated and unsupported files, wrong names, metadata directories, a plain file with an end record look-alike (data-model.md `Limits`, `Problem.reason`; FR-008 to FR-010)
- [X] T028 [US2] Extend `internal/build/redactpass.go` to scan archive entries with the same content rules, return findings and problems, update the other callers in `internal/pipeline/profiles.go`, keep the raw scan, and escape names in findings with `safetext`; tests with planted credentials per format and level (data-model.md `Finding.entry`; FR-008, FR-017)
- [X] T029 [US2] Report `unscanned-archive` notices on stderr before pass 1 and once in the build report through `build.Options`, `build.Result`, `internal/pipeline/build.go` and `internal/cli/build.go`; add a benchmark with 200 archives (FR-010)
- [X] T030 [US4] Escape in `plan.Notice`, in a last pass over the notices and unresolved reasons of `plan.Build`, in the profile override notices that `pipeline.Plan` adds after it, in `pipeline.RuntimeNotices`, in the printed log tail of `internal/cli/build.go` and in the verify table of `internal/cli/verify.go`; test an ESC sequence in a base image variable and in a `PATH` entry on console, JSON and `plan.yaml` (FR-017) Also escape the base image facts that `internal/cli/probe.go` prints and paths of the image in error messages (FR-017)
- [X] T031 [US4] Add `internal/pipeline/platform.go` with `DefaultPlatform` as in research R-07, make `SelectPlatform` take the default as a function, use it in probe, plan and build, carry the origin to `plan.LockError` and the unsupported platform error, with tests for flag, manifest, engine, fallback, timeout, unsupported architecture and an unchanged plan file (data-model.md `Default platform.origin`; FR-015, FR-016)
- [X] T032 [US4] Use the same default in `internal/cli/lock.go`, with an engine that is optional; tests in `internal/cli/lock_test.go` for an engine of another architecture, no engine, and a flag that prevents the question (FR-015, FR-016)
- [X] T033 [US4] Amend FR-026a in `specs/001-sandcast-standalone-build/spec.md` with a reference to FR-015, update the default in `skills/build/SKILL.md`, `skills/capture/SKILL.md`, the flag help texts, `docs/cli.md`, `docs/configuration.md`, `docs/guides/cross-arch.md`, `docs/guides/capture.md` and README where it applies (FR-015, FR-029)
- [X] T034 [US2] Document archives, limits and the `unscanned-archive` notice in `docs/guides/build.md`, `docs/guides/capture.md` and `docs/cli.md`; add the entries of this phase to `CHANGELOG.md` with the changed default platform; run `make verify`, commit the phase (FR-029)

**Checkpoint**: User Stories 2 and 4 work alone.

---

## Phase 6: Workspace isolation (Priority: P2, last on purpose)

**Goal**: Tools never come from the workspace (User Story 5, FR-018 to FR-024).

**Independent Test**: the integration cases of quickstart.md, section 7.

- [X] T035 [US5] Extend the probe in `internal/probe/script.go`, `types.go`, `parse.go` and the names in `CheckHash` of `internal/component/types.go`: names from `provides` after the installer list, dangling links with a target followed link by link, the fact whether links can be resolved, the search path table with every variable of research R-12; stop printing `paths`; raise the cache format to 5 in `internal/probe/cache.go`; update `script.golden`; tests in every shell the script tests use, and with a missing `readlink` (data-model.md `Probe result.dangling`, `Probe result.resolves_links`; FR-018, FR-021) Include the probe additions of research R-10: missing default session directories, links to files that are not executable, and components that exist only as a stored fragment (`internal/pipeline/probe.go`)
- [X] T036 [US5] Add the rule for linked binaries in `internal/plan/delta.go` as in research R-10 (two `PATH` orders with the mise shims first in the session order, dangling links of a component whose check failed, `provides` names, unlocked and locked mise, package, script and stored fragment, optional components), fill `image.removed_links` and `components[].path_bins`, replace the old notice, and report when links cannot be resolved; table tests including the community base image layout and the unchanged cases (data-model.md `Delta entry and plan.removed_links`, `Delta entry and plan.path_bins`; FR-018, FR-019) List only plain paths in `image.removed_links`; any other link path makes the component unresolved
- [X] T037 [US5] Add the `05-links` section in `internal/build/links.go` and `assemble.go`, directly after `FROM` and as root, that removes only links into the home and prints each removal; run the script in tests against a fake tree (link, file, link to elsewhere, linked directory, changed since the probe); no section without links (FR-019) Quote every path, write the planned removals to the build log before pass 1, and remove `/usr/local/bin/mise` before the download in the mise section (`internal/plan/fragments.go`, golden file)
- [X] T038 [US5] Extend the resolve script and parser in `internal/build/resolve.go` with the first hit per `PATH` order and fail the build as in FR-024, with a notice for other missing binaries and `/usr/sbin` and `/sbin` for the primary one; tests for a mise shim, a package in sbin, a linked directory, a missing primary binary and components that are not covered (FR-024) A first hit in the home fails the build for every component; a missing hit only for covered ones
- [X] T039 [US5] Set uv's directory in `internal/plan/plan.go` as in research R-11: precedence, set before `clearImageEnv`, export through the session script, directory, policy path, guard, notice for a replaced base value; update golden files with `UPDATE_GOLDEN=1` and review their diff (data-model.md `Delta entry and plan.image.env`; FR-020)
- [ ] T040 [US5] Clean search path variables by the table in `clearImageEnv` (`internal/plan/plan.go`) with a plan test and a probe test per variable, special entries kept in place, and check the marked claims of research R-12 against the sources of Perl, RubyGems, Guile, Lua and Java (data-model.md `Search path rule.separators`, `Search path rule.special`; FR-021)
- [ ] T041 [US5] Check the tools that read an empty value differently against their sources, and rewrite the known limitations of `docs/guides/build.md` with that list, the remaining cases of FR-023 and the loss of an interpreter that uv installed at run time when the sandbox is recreated; update `docs/configuration.md`, `docs/cli.md`, the known limitations and changed defaults in `CHANGELOG.md`, and the section list of the guide (FR-022, FR-023, FR-029)
- [ ] T042 [US5] Add integration cases in `tests/integration/workspace_test.go` with a derived base image: a link for a package, a script and an unlocked and a locked mise component, a dangling link, uv's planted interpreter with `uv python find` and `uv run`, a search path with a relative entry, each with a control that shows the planted file would run; run them one at a time and remove the images (FR-018 to FR-021, FR-024)
- [ ] T043 [US5] Run `make verify`, commit the phase

**Checkpoint**: All stories work.

---

## Phase 7: Polish and cross-cutting checks

- [ ] T044 Run the integration tests that the changes touch, one at a time, and remove their images: the tests for lockfile versions, two-pass build, overmount and workspace in `tests/integration/`
- [ ] T045 Check that the commits before Phase 6 build and pass `make verify` without Phase 6 (NFR-004), in a separate temporary worktree that is removed afterwards
- [ ] T046 Go through quickstart.md and the success criteria of spec.md, and compare `docs/` and `CHANGELOG.md` with contracts/ for wrong or missing statements

---

## Dependencies

- Phase 2 blocks all others: T009 before T015, T017 and T018; T003 before T004, T005 and T007 (shared files); T006 before new engine tests; T007 before T013.
- Phase 3: T013 and T014 before T015 and T017; T017 before T018.
- Phase 4: T021 before T022 and T023. T024 is independent.
- Phase 5: T026 before T028 and T030; T027 before T028; T028 before T029; T031 before T032.
- Phase 6: T035 before T036 and T040; T036 before T037 and T038; T039 before T040 (both change the image environment); T037 to T040 before T042.

## Parallel Opportunities

- T024 next to T021; T026 and T027. T003, T004 and T005 all change `internal/manifest/manifest.go` and run one after the other.
- Only one full test run may be active at a time, so parallel tasks share the test run at the end.

## Implementation Strategy

The smallest useful delivery is Phase 2 and Phase 3. Each later phase adds one theme and can be delivered alone. Phase 6 can move to its own branch.
