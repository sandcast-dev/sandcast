# Research: Idea-inbox hardening batch

Decisions for [spec.md](spec.md), based on the code at `a6b5a4d`. Facts about other tools that come from general knowledge and still need a check during implementation are marked **(verify)**.

## R-01 Order of work and split point

- **Decision**: Five commit groups: structure (FR-025 to FR-028), logs (FR-001 to FR-007), lifecycle (FR-011 to FR-014), platform and scan (FR-008 to FR-010, FR-015 to FR-017), workspace isolation (FR-018 to FR-024). Each group carries its own changelog entries and documentation. The probe cache format increases only in the last group.
- **Rationale**: NFR-004. Every group builds and passes the tests alone, so the last one can move to another branch.
- **Alternatives considered**: Grouping by package. Rejected: `internal/build` and `internal/plan` would mix refactoring with behavior.

## R-02 Build steps and ownership of build.log

- **Decision**: First split `build.Run` into functions (context, stage, adapt, final image with the output scan, push), one file each, without a change in behavior. In the log group, `pipeline.Build` opens the log right after the lock through `build.OpenLog(dir)` and passes it in. `build.Run` ends after the output scan. `pipeline.Build` then runs verify and calls `build.Push`.
- **Rationale**: FR-001 wants the log started before the plan outputs are written, and FR-006 wants verify between the output scan and the push. Both live in `pipeline`, so the log and the order belong there.
- **Alternatives considered**: A verify callback in `build.Options`. Rejected: it hides the order and makes `build` depend on the pipeline.

## R-03 Phase markers

- **Decision**: One form, `### sandcast <phase>: <detail>`, defined in [contracts/build-log.md](contracts/build-log.md). The log type keeps the current phase and writes the outcome line in `Finish`, which `pipeline.Build` defers.
- **Rationale**: The existing pass and push lines already have this form. The outcome comes from the returned error and the context, never from its text (FR-002).
- **Note**: A command inside the image can print a line that looks like a marker. The markers serve progress only. Success is decided by the exit status and the report, and the skill says so.

## R-04 Streaming push output

- **Decision**: `redact.LineWriter` wraps the log and the progress writer. It collects bytes until `\n` or `\r`, replaces credentials in the complete line and writes it with `\n`. From a line that starts a private key block until its end line it writes nothing, then one placeholder. The limit for a line and for a held block is 1 MiB. It keeps the last five redacted lines for the error text. `Close` flushes the rest and replaces an unfinished block.
- `Engine.Push` already streams to the given writer. Its error no longer contains output. `build.Push` adds the redacted tail.
- After the push, `build.Push` reads its section of the log back and runs the normal scan on it. On a finding it rewrites the section with the replacer of the line writer, so the placeholder numbers go on and no number stands for two secrets (FR-005), and falls back as the edge case describes.
- A write error is remembered and does not stop the push, because the writer reports success to the engine.
- **Alternatives considered**: Writing raw output and cleaning it afterwards. Rejected by constitution principle IV.

## R-05 Host commands

- **Decision**: A new leaf package `internal/proc` with `Command(ctx, grace, name, args...)` and `Run(cmd)`. `Command` sets the SIGTERM cancel and the wait delay. On Linux `Run` sets `Pdeathsig: SIGTERM` and locks the goroutine to its thread until the command has ended. `engine`, `mise`, `gateway`, `harness` (git) and `capture` (host versions) use it. A test fails when production code outside `internal/proc` calls `exec.Command` or `exec.CommandContext`.
- **Rationale**: The kernel sends the parent death signal when the thread that created the child ends, not the process. Go may end a thread, so without the lock a child could be stopped while sandcast still runs (second sentence of FR-012). Go's fork code already handles a parent that dies before the signal is set: the child compares its parent process and signals itself (checked in `syscall/exec_linux.go`).
- **Grace periods**: 15 seconds for engine, mise and `openshell`, 2 seconds for git and host versions. `podman info` runs through the engine and keeps 15 seconds.
- **macOS**: no equivalent. The guide explains how to find a leftover `podman build` and stop it. The container side is covered by `--init` only when the client gets a signal.
- **Test**: a Linux-only test starts a helper process that runs a child through `proc`, kills the helper with SIGKILL and waits for the child to end. On this Mac it runs as a cross-compiled test binary in a small container.

## R-06 Probe cache cleaning

- **Decision**: `Cache.prune(now)` runs once after a probe has stored something. It handles only direct children of the `probe` directory: `facts`, `checks`, `facts-v<N>` and `checks-v<N>` with N below the current format are removed. In the current directories it removes facts files, check files and then empty check directories by modification time (30 days), and temporary files older than one day. Names are matched by the patterns the cache writes. Errors are ignored.
- **Rationale**: Modification time is the write time, because every write goes through `AtomicWriteFile`. No index file is needed.
- **Consequence**: An image that is used daily is probed again every 30 days when another probe triggers the cleaning.

## R-07 Default platform

- **Decision**: `pipeline.DefaultPlatform(ctx, engine, fallback)` returns the platform, its origin (`engine host` or `sandcast binary`) and an optional message. It calls `HostArch` with a 15 second limit. `SelectPlatform` gets it as a function, so it runs only when flag and manifest are empty. `plan.Selected.Source` stays `host`. The origin travels in memory only (`Probed`, `Planned`, `plan.LockError`).
- `sandcast lock` selects an engine for this purpose only. Any failure leads to the fallback with a message.
- **Rationale**: FR-015, FR-016 and NFR-001. A plan never records which machine answered.

## R-08 Archives

- **Decision**: A new package `internal/archive` with a walker that takes the content, limits and a visitor. It recognizes:

| Format | Recognized by | Handling |
|---|---|---|
| zip | end record in the last 65,557 bytes (record plus the longest comment), or a local header at the start | `archive/zip` |
| gzip | `1f 8b 08` | `compress/gzip`, content may be a tar |
| bzip2 | `BZh1` to `BZh9` and the block signature | `compress/bzip2`, content may be a tar |
| tar | `ustar` at offset 257, or a valid header checksum | `archive/tar` |
| xz, zstd, 7z, rar | their signatures | reported as unsupported |

- A zip entry with a compression method that Go cannot read is a problem of the kind `unsupported format zip method <n>`.
- `build.RedactPass` becomes a scan that returns findings and problems. Its callers in `internal/pipeline/profiles.go` (export and import staging) change with it and fail on findings as today. It still scans the raw bytes of every file, then the entries of archives with the same content rules (YAML by name, text otherwise). Problems of the three scans are merged by path and reason.
- A file whose tail looks like a zip end record but that is no zip and does not start like one is a plain file, not a damaged archive.
- Only one entry is in memory at a time. Its size is bounded by the limits of FR-009.
- **Alternatives considered**: Unpacking to a temporary directory. Rejected: FR-009, and it would write credentials to disk.

## R-09 Control characters

- **Decision**: A leaf package `internal/safetext` with `Escape` (all control characters) and `EscapeLines` (keeps tabs and line ends). Escaped form: `\x1b` for one byte values, `\u202e` for others, `\xNN` for invalid UTF-8. Backslashes stay, so escaping twice changes nothing. `plan.Notice`, a last pass over the notices and unresolved reasons in `plan.Build`, the profile override notices that `pipeline.Plan` adds after it, the runtime notices, the scan findings, the printed log tail and the verify table use it.

## R-10 First hits on PATH and links into the overmount home (#22)

- **Probe**: For every binary (installer list, then the other `provides` names) the probe additionally reports links on the `PATH` whose target does not exist, with the target followed link by link. A new fact says whether the image can resolve links. The regular hits stay as they are, so versions and existing decisions do not change. `Component.CheckHash` covers the additional names, because it keys the cached check.
- **Plan**: A pure function orders the hits of a binary by two lists: the image `PATH` after the hidden entries are removed (`splitOvermountPath`), and the fallback session `PATH` (the mise shims, `sessionPathDirs`, then `OpenShellDefaultPath`, the order that `_sandcast_path` produces). A binary is *linked* when the first hit of either order lies outside the home and resolves into it. `DeltaFor` treats a linked binary like a hidden one. A locked mise component keeps `shadow`, which already puts the shims first. The rule runs whatever the status of the check is: a dangling link makes the check fail, while `DeltaFor` today looks at the hits only when the check found the tool.
- `provides`-only names are those that `Component.Bins()` does not return. They are judged only for links, never for the "every hit is hidden" rule (FR-018). A component without an installer list gets its `provides` names from `Bins()`, so today's rule for them stays.
- The plan records the links to remove in `image.removed_links` and the names to check in `components[].path_bins`, both only when needed.
- **Image**: A section `05-links`, directly after `FROM` and with `USER root` (the base image user may not write to `/usr/local/bin`), removes each listed path when it is still a link that resolves into the home and its directory does not. It prints one line per removal. Without links the section is absent.
- **Check after installation**: The resolve script also prints, for every component, the first hit and its target for both `PATH` orders. The build fails when one lies in the home, for every component, or when the primary binary of a covered component has no hit (with `/usr/sbin` and `/sbin` added). It is part of the resolve phase, so the stage image is kept for debugging.
- **Why not a `RUN` check**: the resolve step already runs as the final user in the finished stage and gives a clear error with component, binary and path.

- **Additions from the plan review**:
  - The check that no first hit resolves into the home covers every component. The rules for a missing hit cover only components with a hidden or linked binary.
  - The `30-mise` section removes `/usr/local/bin/mise` with `rm -f` before the download, because `curl -o` writes through a link and every shim runs that file.
  - A wanted component without a definition but with an active stored fragment is probed with `DeclaredBins` and `DefaultCheck`. The result is used only for the link rule.
  - Only paths that match `plainDirRe` go into `image.removed_links`, and the section quotes them with `shell.Quote`. For any other path the component is unresolved with the reason.
  - The probe also searches the directories of `OpenShellDefaultPath` that the image `PATH` lacks and reports these hits separately, so that they do not change versions or existing decisions.
  - A link counts as dangling when it is no regular hit because its target is missing or is not an executable file.
  - `build.Run` writes the planned removals to the log before pass 1, because a cached layer does not repeat its output.

## R-11 uv's Python directory (#23)

- **Decision**: `/opt/sandcast/uv/python`, set as `UV_PYTHON_INSTALL_DIR` in every OpenShell image. The directory belongs to the final user and is read-write in the policy. Order of precedence: component, harness, absolute base image value outside the home, default. The chosen value always goes into the image environment of the plan, so the session script exports it. `checkOvermountGuard` covers the variable. The value is set before `clearImageEnv` runs. Otherwise a base value in the home would land in `image.cleared`, and the session script would unset the variable instead of exporting it.
- **Rationale**: uv can be in the base image without being a component, or be installed later, so the setting cannot depend on the plan's components.
- **Checked**: uv 0.13.14 uses a planted interpreter with the variable empty or unset, and does not with the variable set to another directory.
- **Consequence**: The session script is now part of every OpenShell image, and golden files change.

## R-12 Search path variables (#24)

One table in `internal/probe` replaces `LoaderPathEnv`:

| Variable | Separator | Empty entry | Kept special entry |
|---|---|---|---|
| `LD_LIBRARY_PATH` | `:` and `;` | current directory | none |
| `NODE_PATH`, `PYTHONPATH`, `RUBYLIB` | `:` | dropped as today | none |
| `PERL5LIB`, `PERLLIB` | `:` | ignored by Perl (checked with 5.34) | none |
| `CLASSPATH` | `:` | current directory | none; `/dir/*` is absolute and stays |
| `GEM_PATH` | `:` | a trailing separator adds the default path (checked with Ruby 2.6, **verify** for a current one) | the trailing separator |
| `GUILE_LOAD_PATH`, `GUILE_LOAD_COMPILED_PATH` | `:` | dropped | `...` (default path) **(verify)** |
| `LUA_PATH`, `LUA_CPATH` and `_5_1` to `_5_5` | `;` | dropped | `;;` (default path) |

- An entry is relative when it does not start with `/`. This also covers Lua templates such as `./?.lua`.
- A variable that keeps only a special entry is not cleared.
- **Tools that read an empty value differently (verify each against its source before it goes into the guide)**: `HF_HOME` (relative `hub` directory), `CLASSPATH` (current directory), `LUA_PATH` and `LUA_CPATH` with their versioned forms (an empty search path without the default, so `require` finds no module; seen with Lua 5.5.1), `GEM_PATH` (only the gem home is left; seen with Ruby 2.6), `PERL5LIB` (an empty value still hides `PERLLIB`; seen with Perl 5.34). Expected to treat empty as unset: uv, npm, GnuPG, Cargo, the XDG variables, Go.

## R-13 Shared rules

- **Sorted keys**: `slices.Sorted(maps.Keys(m))` everywhere, all helpers removed. It returns nil for an empty map, while most helpers return an empty list. Where the list reaches JSON or YAML, the empty list has to stay (FR-027).
- **Binary names**: a leaf package `internal/binname` with `Valid`, used by `component`, `manifest` and `probe`.
- **Primary hits**: `CheckResult.Paths` and the fallback in `binHitsOf` go away. `Bins[0]` is the only source. New cache entries have no `paths` field, and an old cache entry that still has it is read without it. The probe script keeps printing `paths` until group 5, and the parser ignores it, because `internal/probe/testdata/script.golden` contains the line and group 1 may not change a golden file.
- **Redaction**: `Redactor`, its URL and header rules, `Forceable`, `SplitUserinfo` and `Redaction` move to `internal/redact`. `Server` takes the fields it needs instead of the manifest type. `harness` keeps a thin function for its own type.
- **Test engine**: `internal/engine/enginetest`. It imports `engine`, so the tests of package `engine` that use it move to `enginetest` or to the external package `engine_test`.

## R-14 Tests that need the engine

- **Decision**: New integration cases use the shipped community base image, which the existing tests use as well, and a small derived base image with planted links. They run one at a time and remove their images. A push is tested with the test engine only.
- **Rationale**: NFR-002, and the engine on the development machine is shared.
