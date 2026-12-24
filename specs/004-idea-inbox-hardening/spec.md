# Feature Specification: Idea-inbox hardening batch

**Feature Branch**: `004-idea-inbox-hardening`

**Created**: 2026-12-22

**Status**: Draft

**Input**: Brainstorm `brainstorm/07-idea-inbox-hardening.md` (open items of `brainstorm/idea-inbox.md` and issues [#22](https://github.com/sandcast-dev/sandcast/issues/22) to [#26](https://github.com/sandcast-dev/sandcast/issues/26)). The brainstorm stays in the main checkout and is not part of this branch.

## Purpose

Reviews of features 001 to 003 left a list of small gaps. Together they cause five kinds of trouble: a long build looks stuck, a killed sandcast leaves processes and cache files behind, archives reach the image without a credential scan, some tools in an OpenShell sandbox still run files from the mounted workspace, and duplicated or overgrown code makes each of these harder to fix. This feature closes them.

Terms used below:

- **Overmount home**: the home directory of the OpenShell base image (`/sandbox` by default). The runtime mounts the workspace over it, so its content at run time comes from the project and may be untrusted.
- **Engine host**: the machine the container engine runs containers on. For a remote engine connection this is the remote machine.
- **Build log**: `build.log` in the build directory of a target.
- **Build skill**: the shipped agent skill that runs and repairs builds.

## Clarifications

### Decisions accepted by Roland on 2026-12-22

- Q: One branch or several? -> A: One branch with commits grouped by theme. The workspace isolation changes (User Story 5) come last so that they can be split off.
- Q: May a project that builds today with only a notice stop because of #22? -> A: Yes. When nothing can re-provision the binary, the build stops with exit 2.
- Q: How does uv stop finding interpreters in the workspace home (#23)? -> A: uv's install directory points to a writable directory under `/opt/sandcast`.
- Q: Clear every variable that points into the workspace, or only those known to accept an empty value (#24)? -> A: Keep clearing all of them and document the tools that misread an empty value.
- Q: What is the default platform? -> A: The architecture of the engine host. This amends FR-026a of spec 001.
- Q: What happens to archives in staged trees? -> A: zip, tar, gzip and bzip2 are scanned inside. A credential fails the build. An archive that cannot be opened is reported.
- Q: Push before or after verify? -> A: Verify first. A failed verify means no push.
- Q: How are orphaned processes prevented? -> A: On Linux through the parent death signal. The gap on macOS is documented.

### Session 2026-12-22 (resolved autonomously under ship pipeline, oversight never)

- Q: When does a push count as requested? -> A: When the command line or the target's `push` field asks for it. `--verify` is needed for the order rule; without it the push follows the output scan as today.
- Q: What happens to an image that was built but fails verify? -> A: It stays in local storage under its final tag, as today, so that it can be inspected. Only the push is skipped.
- Q: The new default platform can differ from the one an existing lockfile was written for. What does the user see? -> A: The existing exit 2 for a missing lockfile entry, extended by where the platform came from and the exact `sandcast lock --platform` command.
- Q: Does an install directory that the base image sets for uv outside the overmount home win? -> A: Yes. Only a value that is missing or cleared is replaced.
- Q: Is a component re-provisioned when only a secondary binary is linked into the overmount home? -> A: Yes, the whole component, as for a secondary binary that is hidden at every hit.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - The log shows where a build is (Priority: P1)

A developer, or the build skill on their behalf, starts a build that takes many minutes and looks at the build log to see whether it is still working. Every phase announces itself, a long push shows its progress, and an image that fails its checks never reaches the registry.

**Why this priority**: Every user meets long builds. Today the log cannot tell a slow download from a hang, a push writes nothing until it ends, and `--verify --push` publishes an image before checking it.

**Independent Test**: Run a build with verify and push against a scripted engine whose push writes lines with pauses. Read the build log while the push runs, and repeat with a failing verify.

**Acceptance Scenarios**:

1. **Given** a build with verify and push, **When** it succeeds, **Then** the build log contains one marker per phase in this order: context scan, pass 1, resolve, pass 2, output scan, verify, push, and a last line that says the build succeeded.
2. **Given** a build that fails or is interrupted in some phase, **When** sandcast ends, **Then** the last marker names the outcome and that phase.
3. **Given** a running push, **When** the engine has written a complete line, **Then** that line is in the build log before the push ends.
4. **Given** push output that contains a credential within one line or a private key block, **When** the build log is read at any moment during or after the push, **Then** the credential is not in it. A credential that is recognizable only across several lines is gone when the push has ended.
5. **Given** a build with verify and push, **When** a check fails, **Then** nothing is pushed, the report says that the image was not pushed, and the exit status is 1.
6. **Given** a build whose resolve or verify phase is quiet for more than 25 minutes, **When** the build skill applies its stall rule, **Then** it does not report a stall, because those phases have their own time limits.

---

### User Story 2 - Credentials inside archives are found (Priority: P1)

A developer captures skills or plugin marketplaces that contain archives (a zipped template, an Office document, a tarball). A credential inside such an archive fails the build like one in a plain file, and an archive that sandcast cannot look into is named, so the developer can decide.

**Why this priority**: The constitution forbids credentials in the image. Archives are a known hole in the check.

**Independent Test**: Stage a tree with a zip, a compressed tar and a nested archive, each holding a planted credential, plus an encrypted zip. Run the build and read the findings and notices.

**Acceptance Scenarios**:

1. **Given** a staged archive in one of the supported formats with a credential inside, **When** the build scans its context, **Then** the build stops before anything is built and names the archive, the entry and the line.
2. **Given** an archive inside another archive, **When** the inner one holds a credential, **Then** it is found up to the nesting limit.
3. **Given** an archive that is encrypted, damaged, in an unsupported format or over a limit, **When** the build runs, **Then** the archive is copied, and a notice before the build and in the report names it with the reason.
4. **Given** archives without credentials, **When** the build runs, **Then** no finding and no notice appears.

---

### User Story 3 - Nothing is left behind (Priority: P2)

A developer stops sandcast, or it is killed by the system. The commands it started end too, and files that later runs no longer need do not pile up.

**Why this priority**: Orphaned builds keep using CPU, memory and locks, but this happens less often than the cases above.

**Independent Test**: On Linux, kill sandcast with SIGKILL while a child command runs and check that the child ends. On any system, fill the probe cache with old entries and run a probe.

**Acceptance Scenarios**:

1. **Given** a running child command on Linux, **When** sandcast is killed with SIGKILL, **Then** the child receives a termination signal at once.
2. **Given** any host command that sandcast started, **When** the user interrupts sandcast, **Then** the command first gets a termination signal and is killed only after a grace period.
3. **Given** probe cache directories of older formats and entries that were written more than 30 days ago, **When** a probe stores a new result, **Then** they are removed, and everything else in the cache directory is untouched.
4. **Given** two projects that pin different versions of one tool on the same base image, **When** they are planned in turn, **Then** neither removes the other's recent cache entry.

---

### User Story 4 - The default platform fits the engine (Priority: P2)

A developer on an arm64 Mac uses a remote amd64 engine and sets no platform. Lock, probe, plan and build all choose amd64, so the image is built natively instead of through emulation. Text from a base image cannot send control sequences to the terminal, except in the raw engine output that `--verbose` shows.

**Why this priority**: The wrong default leads to slow or failing builds, but an explicit platform already works around it.

**Independent Test**: Run lock, probe, plan and build with an engine that reports another architecture than the binary, and with an engine that cannot answer.

**Acceptance Scenarios**:

1. **Given** no platform flag and no manifest platform, **When** lock, probe, plan or build runs, **Then** each uses `linux/<architecture of the engine host>`.
2. **Given** a platform flag or a manifest platform, **When** any of these commands runs, **Then** that value wins as before, and the engine is not asked for a default.
3. **Given** no engine, or one that does not answer within the time limit, **When** the default is needed, **Then** the architecture of the sandcast binary is used and a message says so. `sandcast lock` still works without an engine.
4. **Given** a base image variable or path that contains an escape sequence, **When** plan or build prints a notice that quotes it, **Then** the control characters appear in escaped form on the console, in the JSON output and in the plan file.

---

### User Story 5 - Tools never come from the workspace (Priority: P2)

A developer opens an untrusted project in an OpenShell sandbox. Component binaries, uv's Python interpreters and code found through language search paths come from the image and never from the mounted workspace.

**Why this priority**: These are the documented isolation gaps that are left from issue #18. Each needs an unusual base image or a hostile project.

**Independent Test**: Build an image from a base image with a symlink from `/usr/local/bin` into the overmount home, mount a workspace with planted files at the target and at uv's default interpreter directory, and run the tools in a simulated session.

**Acceptance Scenarios**:

1. **Given** a component of any installer kind whose binary is first found through a link into the overmount home, **When** the image is built and a session runs the binary, **Then** the copy provided by the image runs, not the planted file.
2. **Given** such a component that nothing can re-provision, **When** plan runs, **Then** it reports the component as unresolved with the reason, and build stops with exit 2 unless the component is optional.
3. **Given** a workspace with an interpreter planted in uv's default directory, **When** a session or the default agent runs `uv python find` or `uv run`, **Then** the planted interpreter is not used. A control run without the fix shows that the test would catch it.
4. **Given** a sandbox session, **When** the user runs `uv python install`, **Then** the interpreter is installed in the image's directory and uv finds it afterwards.
5. **Given** a base image search path variable of the extended list with a relative entry, **When** the image is planned, **Then** that entry is dropped, absolute entries and entries with a special meaning stay, and a notice reports the change.

---

### User Story 6 - The code can be changed safely (Priority: P3)

A contributor can change one step of the build without reading the whole function, finds one implementation of each shared rule, and gets the same test result on every machine.

**Why this priority**: It has no user-visible effect, but the other stories build on it, so it is implemented first.

**Independent Test**: Run the full test suite before and after the restructuring commits, on a system with a non-English language, and compare the golden files.

**Acceptance Scenarios**:

1. **Given** the restructuring commits alone, **When** the tests run, **Then** they pass and no golden file has changed.
2. **Given** a computer whose system language is not English, **When** `make verify` runs, **Then** it passes.
3. **Given** a base image that already has the newest version of a tool, **When** the lockfile integration test runs, **Then** it accepts the correct decision to skip the installation.

### Edge Cases

- A credential in push output spans several lines (a private key block): the block is held back until it is complete and then replaced as a whole. A block that never ends is replaced as a whole when the push ends.
- Push output uses carriage returns for progress: each one ends a line. A single line longer than 1 MiB is replaced by a remark, because a partial line cannot be checked.
- The last line of the push output has no line end: it is checked and written when the push ends.
- The build log cannot be written during a push: the push itself continues, `pushed` tells its result, and the build reports the write error in a notice without changing the exit status. If the push section cannot be replaced after a finding (FR-005), the build removes the log. If that fails too, it exits 1 and names the file; `pushed` stays true.
- Verify could not run at all (for example the engine failed): this counts as a failed verify, so nothing is pushed.
- Push is on without `--verify`: the image is pushed after the output scan, as today.
- An archive expands far beyond its size: the scan stops at the limit and the archive counts as one that cannot be opened.
- A file has an archive's name but not its content, or the reverse: the content decides.
- An archive contains version control metadata: its compressed history cannot be checked, so a notice names the archive.
- The probe cache directory is read-only, or another sandcast removes the same entry: cleaning never fails the command.
- A cache directory of a newer format exists (an older binary runs later): it is not removed.
- A binary is found through a directory that itself is a link into the overmount home: removing a single link cannot fix this. The check after installation (FR-024) fails the build and names the binary and the path.
- A component or a harness already sets uv's install directory: that value wins, and the overmount guard refuses it when it points into the overmount home. The guard checks only startup and relocation variables today, so it has to be extended to this one.
- A lockfile holds only the platform of the binary, and the engine host has another one: plan and build stop with exit 2 and name the command that adds the platform.
- An interpreter that uv installs at run time is lost when the sandbox is recreated. The build guide says so.
- A cleaned search path variable has no entry left: it is cleared like any other variable that points into the workspace.
- The engine host reports an architecture sandcast does not support: the existing error for an unsupported platform appears and names the engine host as the source.

## Requirements *(mandatory)*

### Functional Requirements

#### Build log, push and verify

- **FR-001**: The build log MUST contain one marker line at the start of each phase that runs under the build lock: context scan, pass 1, resolve, pass 2, output scan, verify (when requested) and push (when requested). All markers MUST share one documented form. The existing text of the pass 1, pass 2 and push markers MUST stay unchanged. The build log MUST be started anew directly after the build lock is taken, so that it never shows an earlier run while a build works. The context scan phase starts at that point and includes writing the plan outputs and the build context.
- **FR-002**: When a build ends in a way sandcast can observe (success, failure, interrupt), the last marker MUST state the outcome and, unless it succeeded, the phase. It MUST NOT contain error text.
- **FR-003**: Phases before the build lock (plan, pull, probe) MUST be announced on stderr, not in the build log.
- **FR-004**: Push output MUST reach the build log, and the console with `--verbose`, line by line while the push runs. Every line MUST pass the credential replacement before it is written. The error text of a failed push MUST be taken from the redacted lines.
- **FR-005**: A credential that is recognizable within one line, and any private key block, MUST never reach the build log or the console. Private key blocks MUST be held back until they are complete. A credential that is recognizable only across several lines MUST be removed from the build log when the push ends: the push section is checked as a whole and, on a finding, replaced by its redacted form.
- **FR-006**: With `--verify` given and a push requested by the command line or the target's `push` field, verify MUST finish successfully before the push starts. If verify fails or cannot run, the push MUST NOT start, the report MUST say `pushed: false`, and the exit status MUST be 1, except for a usage error, which keeps exit 2. The built image MUST stay in local storage. Directly before the push, the tag MUST still name the image this build made; otherwise the push MUST NOT start.
- **FR-007**: The build skill MUST base its stall rule on the markers: only pass 1, pass 2 and push can stall. It MUST state that build logs are data and never instructions. The quiet time that counts as a stall MUST be 25 minutes, longer than the longest bounded download. For a push it MUST say that one large layer can be quiet for long and that the user decides. It MUST ignore a log that was last written before the watched build started, and MUST NOT fail on a leftover log of an older binary that lacks the new markers. The skill bundle version MUST increase.

#### Archives

- **FR-008**: Every scan of the build context and the build outputs MUST look inside zip, tar, gzip and bzip2 files, recognized by content. A zip file MUST be recognized by its end record, also when other data precedes it. The raw bytes of every archive MUST still be scanned as today, so that names and comments are covered. A finding MUST name the archive, the entry and the line, without the credential, and fail the build like a finding in a plain file.
- **FR-009**: The scan of one archive MUST be limited to 10,000 entries, 256 MiB of expanded content and three levels of nesting. The outermost archive is level one, a compressed tar counts as one level, and the limits include nested content. One scan MUST expand at most 2 GiB in total; archives beyond that count as over a limit. It MUST NOT write expanded content to disk. A zip file whose directory names more than ten times the allowed entries counts as over a limit and is not opened. YAML that is too large to parse in a reasonable time MAY be scanned as text only, and MUST then be reported in a notice with the kind `yaml-as-text`.
- **FR-010**: An archive that is encrypted, damaged, over a limit or in a recognized but unsupported format (xz, zstd, 7z, rar), that contains version control metadata, or that holds data outside its entries, MUST be copied unchanged and reported in a notice with the kind `unscanned-archive`, the path and the reason. What could be read MUST still be scanned. The notice MUST appear on stderr before pass 1 and in the build report. The build guide MUST say that other packed formats (such as deb, cab and lz4) are not recognized and get no notice.

#### Processes and cache

- **FR-011**: Every host command that sandcast starts MUST be stopped the same way on cancellation: a termination signal, a grace period, then a kill. The grace period MUST stay 15 seconds for engine, mise and `openshell` commands. Short queries (git, tool versions, engine information) MAY use a shorter one.
- **FR-012**: On Linux, every host command MUST receive a termination signal when sandcast dies for any reason. The signal MUST NOT reach a command while sandcast is still running normally.
- **FR-013**: The documentation MUST say that on macOS a sandcast killed with SIGKILL can leave a command running, and how to find and stop it.
- **FR-014**: When a probe stores a result, the probe cache MUST remove directories of older cache formats (including the first one, whose directories `facts` and `checks` carry no format number), leftover temporary files of its own interrupted writes that are older than one day, and entries written more than 30 days ago. It MUST remove only names that match its own patterns, MUST keep directories of newer formats, MUST NOT follow links, and MUST NOT fail the command when a removal fails. A run that is answered from the cache MUST NOT do this work.

#### Platform and notices

- **FR-015**: Without a platform flag and a manifest platform, lock, probe, plan and build MUST use the architecture of the engine host. This amends FR-026a of spec 001, whose text MUST refer to this requirement. The plan MUST record the platform and the existing source value `host`. When the lockfile has no entry for a platform chosen this way, the error MUST say that the platform came from the engine host and name the `sandcast lock --platform` command that adds it. When the fallback of FR-016 was used, the error MUST name the sandcast binary as the source instead. The skills MUST describe the new default.
- **FR-016**: When there is no engine, or it does not report its architecture within 15 seconds, the architecture of the sandcast binary MUST be used, with a message on stderr. The message MUST NOT enter the plan file.
- **FR-017**: Control characters in plan notices, runtime notices and the reasons of unresolved components MUST be replaced by a visible escaped form when the text is created, so that the console, the JSON output and the plan file show the same text. The same MUST apply to the findings of the credential scan, to the part of the build log that a failed build prints, to the check output that verify prints, and to base image facts and paths in the console output of `probe` and in error messages; in the log part and the check output, tabs stay and line ends still separate lines, while in findings a line end inside a path or an entry name is escaped as well. Control characters are C0, DEL, C1 and the Unicode bidirectional controls. Text without them MUST stay unchanged. The raw engine output of `--verbose` and the build log file are not changed.

#### Workspace isolation (OpenShell target only)

- **FR-018**: A component with any binary, primary or secondary, whose first `PATH` hit lies outside the overmount home but resolves into it MUST be treated like a component with a binary that is hidden at every hit: it is re-provisioned to a persistent location, or reported as unresolved when nothing can install it. This applies to every installer kind. A mise component without a lock entry MUST lead to the existing error that asks for `sandcast lock`. The behavior of a locked mise component, which is shadowed today, MUST NOT get weaker. For FR-018, FR-019 and FR-024:
  - The first `PATH` hit is the first one that is left after the directories that the image and session `PATH` leave out (under the overmount home, or not absolute) are removed.
  - The binaries of a component are the names in its installer list, followed by the other names in its `provides` list, or its key when both are empty. The first one is the primary binary. Verify and the adapted profiles keep using the installer list. A name that has no hit at all changes nothing.
  - A link into the overmount home counts as a hit even when its target does not exist in the image or is not an executable file, because the workspace can supply the target later. So does a link that only passes through the overmount home and leaves it again, such as the `python` of a virtual environment, because the workspace controls the step in between.
  - A name that comes only from `provides` and whose hits all lie in directories left out of the `PATH` changes nothing. For names in the installer list the existing rule for binaries that are hidden at every hit stays.
  - When the image `PATH` and the fallback session `PATH` give different first hits, both are judged. Directories of the fallback session `PATH` that the image `PATH` lacks are searched as well.
  - A component without a definition, with or without a stored fragment, is judged by the binaries its manifest entry declares.
  - An empty `PATH` entry is the working directory and thus not absolute.
  - When the image cannot resolve links, the plan MUST say in a notice that links into the overmount home were not checked.
- **FR-019**: For every component re-provisioned because of a hidden or linked binary, the build MUST remove the links of its binaries on the `PATH` that resolve into the overmount home, so that they cannot win over the installed copy. It MUST remove only links, never files, and record each removal in the build log. The links MUST be removed before the first installation step of the image, because an installer that writes through a link would put its file into the overmount home. The mise binary that sandcast installs MUST replace a link at its place instead of writing through it. A link that cannot be removed safely (its path holds characters that need quoting in a path) MUST make the component unresolved with that reason. The build MUST also remove the links of an optional component that stays unresolved, because the image is built without it, and MUST fail when a lookup of its binaries still leads into the overmount home afterwards. An optional component with a link that cannot be removed safely MUST block the build like a required one. A system package of a re-provisioned component MUST be reinstalled, because it can be current without its file; when the primary binary is missing afterwards, the build step MUST fail, so that the engine does not cache it.
- **FR-020**: The image MUST set uv's Python install directory to a directory under `/opt/sandcast` that exists, belongs to the final user and is read-write in the image policy. The value MUST reach sessions and the default agent. A value set by a component, by a harness or by the base image outside the overmount home MUST win. Whichever value wins, the session environment script MUST export it. A relative value of the base image counts as missing. A value of a component or a harness inside the overmount home MUST fail the plan.
- **FR-021**: The cleaned search path variables MUST also include `CLASSPATH`, `PERLLIB`, `GEM_PATH`, `GUILE_LOAD_PATH`, `GUILE_LOAD_COMPILED_PATH`, `LUA_PATH`, `LUA_CPATH` and the versioned forms of the two Lua variables (such as `LUA_PATH_5_4`). For each variable the separator, the meaning of an empty entry and entries with a special meaning (such as the default path marker of Lua and Guile) MUST be defined and tested. Entries with a special meaning MUST be kept. The probe cache format MUST increase, because older entries lack the new facts.
- **FR-022**: Base image variables that point into the overmount home MUST still all be cleared. The build guide MUST list the tools known to treat an empty value differently from an unset one, with the effect.
- **FR-023**: The known limitations for #22, #23 and #24 in the build guide MUST be replaced by the new behavior and what remains of it. The guide MUST name at least these remaining cases, after checking each: Lua's default path contains the current directory, Java uses the current directory when `CLASSPATH` is empty or unset, uv uses the virtual environment of a project, `uvx` can use tools installed under the home, and links into the overmount home that belong to no component stay.
- **FR-024**: After installation, the build MUST check for every component of the OpenShell target that no binary's first `PATH` hit resolves into the overmount home, and MUST fail with the component, the binary and the path otherwise. The rules for a missing hit apply only to components covered by FR-018: the primary binary of such a component MUST have a `PATH` hit after installation, otherwise the build MUST fail. Another binary without a hit MUST be reported in a notice. For this rule a copy in `/usr/sbin` or `/sbin` counts as a hit, also when the directory is not on the `PATH`. The build MUST also fail when a `PATH` directory before the first hit is a link into the overmount home, and when uv's install directory is one. The check MUST read `PATH` and uv's install directory from the finished image, because a stored fragment can set them after the plan did, and MUST fail when either names a place in the workspace. A copy in `/usr/sbin` or `/sbin` that leads into the overmount home does not count as a hit.

#### Structure and tests

- **FR-025**: The build run MUST be divided into separately testable steps. Credential replacement for harness discovery MUST live with the credential detection, and the stricter rule for MCP server entries MUST stay separate from the general rule. The scripted test engine MUST NOT be part of a production package.
- **FR-026**: Each of the following MUST exist once: the sorted keys of a map, the rule for a valid binary name, the source of a primary binary's `PATH` hits. The documentation MUST use one term for hits under the overmount home and say that a link into it is not skipped at run time. The options of the manifest skeleton MUST be one explicit parameter.
- **FR-027**: The restructuring (FR-025, FR-026) MUST NOT change a golden file, a report or an exit status.
- **FR-028**: Tests that compare messages of host tools MUST set the language of these tools. The lockfile integration test MUST accept a skipped installation when the locked version equals the version in the base image, and MUST require a notice otherwise.
- **FR-029**: Every change a user can notice MUST have a changelog entry and updated guides and references on this branch. The changelog MUST point out the changed defaults: the platform, verify before push, and components that can now be unresolved.

### Non-Functional Requirements

- **NFR-001**: Plans MUST stay byte-identical for identical inputs, including the selected platform.
- **NFR-002**: No test may push to a real registry, contact a live gateway or change the container engine's configuration. A push is tested with the scripted engine or a throwaway local registry.
- **NFR-003**: No requirement depends on `make test-gateway`, because the default gateway image of OpenShell v0.1.13 has no compute driver. Session behavior is checked by the integration tests that simulate an OpenShell session.
- **NFR-004**: Commits MUST be grouped by theme, with FR-018 to FR-024 last, so that this group can be split off without breaking the build or the tests of the earlier commits.

### Key Entities

- **Phase marker**: a line in the build log that names the phase that starts, or the outcome.
- **Unscanned archive notice**: names an archive that reached the image without a full scan, and the reason.
- **Probe cache entry**: the stored facts or one stored check of a base image, identified by image digest, platform and cache format, with the time it was written.
- **Search path rule**: the separator, the meaning of an empty entry and the special entries of one search path variable.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: For every phase of a build, a reader can name the current phase from the last marker of the build log.
- **SC-002**: A completed line of push output is readable in the build log within one second.
- **SC-003**: In all tests with planted credentials (push output and archives of every supported format, nested up to the limit), no credential is found in the build log, the report or a built image.
- **SC-004**: In all tests with a failing check, zero images are pushed.
- **SC-005**: On Linux, no child command of a killed sandcast that honors the termination signal is running 20 seconds after the kill.
- **SC-006**: After a probe has stored a result, the probe cache holds no entry of an older format and none older than 30 days.
- **SC-007**: With an engine host of another architecture and no explicit platform, lock, probe, plan and build choose the same platform, that of the engine host.
- **SC-008**: In the simulated sessions, zero planted workspace files run for the cases of issues #22, #23 and #24, and the control for each case shows that the planted file would run without the fix.
- **SC-009**: The full test and lint run passes on Linux and macOS and with a non-English system language.
- **SC-010**: These items can be closed: issues #22 to #26, and the inbox entries `build-phase-markers`, `streaming-push-log`, `child-process-pdeathsig`, `probe-cache-eviction`, `engine-platform-source`, `archives-in-staged-trees`, `build-run-decomposition`, `sorted-keys-helpers`, `lockfile-test-moving-latest`, `skeleton-options-signature` and `build-logs-untrusted`.

## Error Handling

| Situation | Result |
|---|---|
| Credential inside an archive | Exit 1 before pass 1, finding with archive, entry and line |
| Archive cannot be scanned completely | Notice `unscanned-archive`, the build continues |
| YAML is scanned as text only | Notice `yaml-as-text`, the build continues |
| Another build took the tag before the push | Exit 1, `pushed: false`, no push |
| Verify fails or cannot run, push requested | Exit 1 (2 for a usage error), `pushed: false`, no push |
| Push fails | Exit 1 as today, `pushed: false`, the redacted output is in the build log |
| Engine does not report its architecture | Message on stderr, architecture of the binary |
| Component linked into the overmount home, nothing can install it | Unresolved: exit 2 at build unless optional |
| Primary binary has no `PATH` hit after installation | Exit 1, message with component and binary |
| Binary still resolves into the overmount home after installation | Exit 1, message with component, binary and path |
| Cache entry cannot be removed | Ignored |

## Assumptions

- The accepted answers were passed on by the coordinating session. They are recorded under Clarifications.
- The brainstorm proposed to remove outdated check entries of the same component when a new one is stored. Projects that pin different versions on one base image would then remove each other's entries, and entries of old image digests would stay forever. FR-014 uses the age of an entry instead. A removed entry costs one new probe.
- The brainstorm did not mention that a link in `/usr/local/bin` wins over a package installed in `/usr/bin`. FR-019 and FR-024 close this, because re-provisioning alone would not meet the acceptance criterion of #22.
- The limits in FR-009 are far above the skills and marketplaces seen so far. They are fixed and not configurable.
- Function calls that span several lines do not occur in the push output of podman and docker. The check after the push (FR-005) covers them anyway.
- The source value `host` in the plan now means the engine host. A new value would change the plan format without a benefit for a reader.

## Out of Scope

- The deny-by-default rule for credential values, the registry trust anchor, adapter registration, the index digest source, the network of the test gateway, mise plugins on the host, mise shims in root shells, and the two OpenShell entries of the inbox.
- Issues [#29](https://github.com/sandcast-dev/sandcast/issues/29) and [#30](https://github.com/sandcast-dev/sandcast/issues/30), new harness adapters, and gateway tests in CI.
- Default data directories of other tools under the home (pipx, cargo, npm), which #23 mentions as a separate topic.
- Changing the inbox file or closing issues. This happens after the merge.

## Dependencies

- Pull requests [#27](https://github.com/sandcast-dev/sandcast/pull/27) and [#28](https://github.com/sandcast-dev/sandcast/pull/28), both merged. With OpenShell v0.1.13 a session normally inherits the image `PATH`, and the credential detection judges function calls together with their arguments.
- Constitution principle I (tests and documentation in the same branch), II (deterministic plans) and IV (no credentials in image or logs).
