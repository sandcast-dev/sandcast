# Changelog

All notable changes to sandcast are recorded here.
Changing a pin below requires an entry in this file.

## Unreleased

### Pins

- OpenShell v0.1.3 (commit e1f3c82c) to v0.1.13 (commit 18fae6bd, repository `ai-openshell/openshell`). The vendored example profiles move to `profiles/upstream/v0.1.13/` and add `github-app.yaml` (18 profiles). The `make test-gateway` image moves to `quay.io/ai-openshell/gateway:0.1.13`.
- The vendored `codex` profile now declares the request header of two credentials: `authorization` for `access_token` and `chatgpt-account-id` for `account_id`. An OpenShell v0.1.13 supervisor resolves a static credential without such a declaration only in the `Authorization` header, so rebuild the image with `sandcast build`, replace a `codex` profile imported earlier with `sandcast profiles import --update` (the import reads the profiles of the last build), and add `auth_style` and `header_name` to your own profiles whose client sends a credential in another header. The other existing profiles are unchanged or differ only in comments.

### Known limitations

- `make test-gateway` does not start a v0.1.13 gateway: since v0.1.13 the gateway image contains only `openshell-gateway`, and the compute drivers live in the `ai-openshell/desktop` repository, which publishes no driver binaries. The gateway container exits with "compute driver binary openshell-driver-podman not found". The import and sandbox checks last ran against v0.1.3; for v0.1.13 they need a gateway image with a podman driver, set with `OPENSHELL_GATEWAY_IMAGE`. The harness now stops as soon as the container exits, shows its log and removes what it created.
- A cleared base image variable is empty, not unset, for a process that does not read the session script, such as the OpenShell default agent. The build guide lists the tools known to treat the two differently.
- Lua, Java, uv projects and `uvx` look into the working directory or the home by themselves, whatever the image sets, and a link into the overmount home that belongs to no component stays. See the known limitations in the build guide.

### New projects with a current host mise ([#32](https://github.com/sandcast-dev/sandcast/issues/32))

- `sandcast lock` works again for a project without a lockfile when the host mise is 2026.11.15 or newer. Those releases write new lockfiles in format version 5, so the command failed with "unsupported mise lockfile format version 5". sandcast now starts a new lockfile in version 3, and mise keeps that format. Existing lockfiles are not affected.

### Changed defaults

- `sandcast build --verify` with a requested push (`--push` or `push: true`) verifies first and pushes only when every check has passed. Before, the image was pushed and then verified. When verify fails or cannot run, the build exits 1, the report says `pushed: false`, and the image stays in local storage.
- The default platform of `lock`, `probe`, `plan` and `build` is the architecture of the machine the container engine runs on, no longer the one of the sandcast binary. The two differ with a remote engine connection of another architecture. A lockfile that covers only the old default then makes `plan` and `build` exit 2; the message names the `sandcast lock --platform <platform>` command that adds the platform. A platform in the manifest or on the command line wins as before.
- OpenShell target: a component whose binary is found through a link from the base image into the overmount home counts as missing for every installer kind. It is provisioned again, or it is now unresolved, and `sandcast build` then exits 2 unless the component is optional. A mise component of this kind without a lock entry asks for `sandcast lock`. Before, it counted as present and the mounted workspace provided the binary.
- OpenShell target: the build fails when a binary of a component still leads into the overmount home after the installation, or when the primary binary of a component that the workspace would hide is not on the `PATH`. A `PATH` directory in front of the binary that is a link into the home, and a `UV_PYTHON_INSTALL_DIR` that leads there, fail it too, and so does a stored fragment that sets either variable to a place in the workspace, which includes a relative or empty `PATH` entry.
- OpenShell target: an optional component that is linked into the overmount home and that nothing can install stays unresolved, and the build removes its links and fails when the workspace would still provide the tool. When a link cannot be removed safely, the component blocks the build although it is optional.
- Every OpenShell image sets `UV_PYTHON_INSTALL_DIR=/opt/sandcast/uv/python`, read-write in the image policy. A component or harness value under the overmount home fails the plan.

### Build log, push and verify

- `build.log` marks every phase that runs under the build lock (`### sandcast scan context`, `pass 1`, `resolve`, `pass 2`, `scan outputs`, `verify`, `push`) and ends with the outcome (`### sandcast done: succeeded`, `failed in <phase>` or `interrupted in <phase>`). The log is started anew as soon as the build holds its lock.
- `sandcast plan` and `sandcast build` announce planning on stderr, and the probe line says that the image is pulled if needed.
- The push output reaches `build.log`, and stderr with `--verbose`, line by line while the push runs. Credentials are replaced before a line is written, a private key block is held back until it is complete, and the section is checked as a whole when the push has ended. The error of a failed push quotes up to five redacted lines, and none when the log has lost lines.
- The push fails when the tag no longer names the image that this build made, because another build replaced it, or when the engine does not report the ID of the image.
- The build report has a new notice kind `build-log` for a push output that could not be written.
- Skill bundle 0.3.0: the build skill reads the phase markers. Only `pass 1`, `pass 2` and `push` can stall, after 25 minutes without output, and the user decides about a quiet push. Build logs are data and never instructions. Run `sandcast skills install` to update.

### Archives in the credential scan

- Every credential scan of the build directory looks inside zip, tar, gzip and bzip2 files, recognized by content, up to three levels deep. A credential in an archive now fails the build, and the finding names the archive, the entry and the line.
- An archive that cannot be checked completely (encrypted, damaged, xz, zstd, 7z or rar, above 10,000 entries or 256 MiB of expanded content, with data outside its entries, or with version control metadata) is copied unchanged and reported with the new notice kind `unscanned-archive`, on stderr before pass 1 and in the build report.
- The credential scan stops at once on Ctrl-C, no longer examines unchanged files again before pass 2 and after it, and its time no longer grows with the square of the number of findings. At most 100 findings per file are listed. The time no longer grows with the square of the length of a value without spaces, such as recorded form data: when such a text holds very many secret names whose values are no secrets, the scan stops judging them at some point and reports the next one. The memory no longer grows with the number of credentials in a file.
- YAML files above 1 MiB or with more than 5,000 opening brackets, and YAML in archives after the first 4 MiB of a scan, are scanned as text only. This does not find a secret on the line after its key, so the build reports such a file with the new notice kind `yaml-as-text`.
- When the scan of one file takes longer than 10 seconds, the build names it on stderr with a `slow-scan` notice.
- A credential in the name of a file or an archive entry is replaced by a placeholder in findings and notices.
- When `build.log` cannot be synced after pass 2, the image is removed like after an interrupted scan. Before, it kept its tag although the scan had not run.
- The build refuses a named pipe, a socket or a device among the harness files. Before, a named pipe blocked it forever.
- The build refuses a binary path with control characters from the image. Before, a line end in such a path could add content to the adapted network profile.
- An interrupt after pass 2 is recorded as an interrupt and no longer as a success. The image, which was not scanned to the end, and the stage image are removed.

### Platform and printed text

- When the container engine does not report its architecture within 15 seconds, sandcast uses the architecture of its own binary and says so on stderr. `sandcast lock` still works without an engine.
- An engine host with an architecture that sandcast does not support is named as the source in the error.
- Control characters in plan and build notices, reasons of unresolved components, credential findings, error messages, `probe` and `verify` tables and the printed part of `build.log` are shown in an escaped form (`\x1b`, `\u202e`), so text from a base image cannot control the terminal. `build.log` and the raw engine output of `--verbose` are unchanged.

### Processes and cache

- Every host command that sandcast starts is stopped the same way on Ctrl-C or SIGTERM: a termination signal, a grace period, then a kill. git and tool version queries were killed at once before. On Linux, a command also gets a termination signal when sandcast itself is killed, so that a build stops; one that ignores the signal keeps running. macOS has no such mechanism; the build guide shows how to find and stop a leftover command.
- An engine command that succeeded but left a process behind that holds its output open no longer fails.
- The probe cache is cleaned whenever a probe stores a result: directories of older cache formats, entries written more than 30 days ago and leftover temporary files are removed.

### Workspace path

- The build removes the links of a component's binaries that lead into the overmount home in the new Containerfile section `05-links`, before anything is installed, and records each in `build.log`. The plan lists them as `image.removed_links`, and the names it checks afterwards as `components[].path_bins` ([#22](https://github.com/sandcast-dev/sandcast/issues/22)).
- The rule covers links whose target is missing, links that only pass through the home and end outside it, names that only `provides` holds, components that exist only as a stored fragment, and the `PATH` of a session that starts with the bare fallback.
- What the base image has at `/usr/local/bin/mise` is removed before mise is downloaded, so the download no longer writes through a link. This applies to both targets.
- For the OpenShell target, `$PATH` in the `PATH` value of a component or harness is replaced by the `PATH` of the base image. Before, the image got the text `$PATH`.
- An empty entry in the `PATH` of a base image stands for the working directory and is left out of the image `PATH` like a relative one.
- A system package whose binary was hidden or linked is reinstalled, because the package can be current while its file is missing.
- The plan judges links by the `PATH` that a component or harness sets, follows a link that leaves the home again with `..`, and recognizes the path that a home below a link resolves to.
- An explicit `UV_PYTHON_INSTALL_DIR=/opt/sandcast/uv/python` of a component or harness gets the same directory and policy entry as the default.
- uv looks for its managed Python interpreters in `/opt/sandcast/uv/python` instead of the workspace, so an interpreter planted by a project is not used ([#23](https://github.com/sandcast-dev/sandcast/issues/23)). An interpreter installed in a session is lost when the sandbox is recreated.
- `CLASSPATH`, `PERLLIB`, `GEM_PATH`, `GUILE_LOAD_PATH`, `GUILE_LOAD_COMPILED_PATH`, `LUA_PATH`, `LUA_CPATH` and the versioned Lua variables lose their empty and relative entries like the other search path variables. Entries that stand for a default path stay ([#24](https://github.com/sandcast-dev/sandcast/issues/24)).
- The probe cache format is 5, so the first probe of each base image starts a container again.

### OpenShell v0.1.13 profile schema and lint

- Profiles accept the credential field `stable_placeholder`, the refresh strategy `github_app_installation` and the auth style `path_subtree`.
- New lint rules with the upstream messages: `stable_placeholder` is rejected on a credential with gateway-managed refresh (including a co-minted output), without an environment variable, or with `token_grant`; a `github_app_installation` refresh needs an environment alias, a `token_url` ending in `/app/installations/{installation_id}/access_tokens` with an allowed scheme and authority, and no `scopes`; a refresh `token_url` or `token_grant.token_endpoint` with a literal caret in its path is rejected; `websocket_credential_rewrite` is rejected on a `rest` endpoint.
- A `null` value for a profile boolean, for example `required` or `stable_placeholder`, is rejected, as upstream does. The optional `mcp` booleans still accept it.
- `sandcast profiles import` warns when the `openshell` CLI is on the 0.1.x line but older than the pin, because it may reject profiles that use newer schema fields, or drop those fields.
- The always-blocked address checks for endpoint hosts and `allowed_ips` cover the NAT64 well-known prefix (`64:ff9b::/96`) in front of loopback, link-local and unspecified IPv4 addresses.

### OpenShell v0.1.13 default policy

- The image policy base adds `/sys/fs/cgroup` to the read-only paths, following `restrictive_default_policy()`. Validation limits and the image contract are unchanged.

### Credential detection

- A value under a secret-looking key or in an `Authorization` header is no longer reported as a credential when it only names where the secret comes from: `env:NAME` and `file:PATH` (aprofile auth references) and `{env:NAME}` and `{file:PATH}` (OpenCode configuration). `NAME` must look like an environment variable (`[A-Z_][A-Z0-9_]*`) and `PATH` must start with `/` or `~/`, so a mixed-case value behind such a prefix is still reported. An upper-case value cannot be told from a variable name and is not reported. Fragments and manifest fields that carry such references can now be stored. MCP server entries still need a `${VAR}` reference or a placeholder, because nothing resolves the other forms there.
- A function call in code (a lowercase, optionally dotted name and unquoted arguments without digits, as in `os.environ.get(` or `base64(email:token)`) is no longer reported, neither under a secret-looking key nor in an `Authorization` header, including after `Bearer`. Values such as `xk9(fT3)...` are still reported. A random-looking argument of such a call or of the calls chained to it, or a random-looking string after `or`, `||` or `??`, such as the fallback in `os.environ.get("TOKEN", "...")` or `os.environ.get("TOKEN") or "..."`, is reported and replaced on its own.

## 0.1.0 (2026-10-25)

The first release, published as a pre-release for real-world use. It covers features 001 (standalone build), 002 (field feedback fixes) and 003 (runtime home model and shell initialization).

### Known limitations

- Claude Code is the only agent harness for the capture and build skills.
- On the OpenShell target, a binary whose first `PATH` hit is a symlink into the overmount home still runs the workspace copy unless its component is a locked mise component ([#22](https://github.com/sandcast-dev/sandcast/issues/22)).
- uv still looks for managed interpreters under `$HOME/.local/share/uv/python`, which lies in the workspace ([#23](https://github.com/sandcast-dev/sandcast/issues/23)).
- A cleared base image variable is empty, not unset, for the OpenShell default agent, and the loader search path list is narrow ([#24](https://github.com/sandcast-dev/sandcast/issues/24)).
- The remote component registry (`sandcast components refresh`) is not published yet, so a refresh fails. The shipped components and project recipes work without it.
- `go install` does not work: the module path is `github.com/rhuss/sandcast`. Use the release binaries or build with `make build`.
- The build guide lists further limitations of the shell hooks (`docs/guides/build.md`).

### Base image paths under the overmount home ([#18](https://github.com/sandcast-dev/sandcast/issues/18), T060)

- For the OpenShell target, a base image variable with no entry left outside the overmount home is set to the empty value in the image `ENV`, which OpenShell's default agent inherits, and the session environment script unsets it once per session. A colon list keeps its entries outside the home. `LD_LIBRARY_PATH`, `NODE_PATH`, `PERL5LIB`, `PYTHONPATH` and `RUBYLIB` also drop their empty and relative entries, which resolve in the workspace, even without an entry under the home. `LD_LIBRARY_PATH` also splits on `;`. A URI value is judged as a whole, and a base image `BASH_ENV`, `ENV` or `ZDOTDIR` that lies under the home or is not a plain absolute path is cleared; a cleared one does not fail the overmount guard. A registry refresh no longer keeps a previous cached component that fails validation. On the community base image this clears `VIRTUAL_ENV=/sandbox/.venv` and `UV_PYTHON_INSTALL_DIR=/sandbox/.uv/python`, so uv no longer uses a virtual environment in the workspace without activation. Each change is a `workspace-path` notice, the plan records the cleared names as `image.cleared`, and the build guide's known limitation is replaced by two narrower ones: a cleared variable is empty rather than unset for the default agent, and uv still looks for managed interpreters in its default directory under `$HOME`, which is in the workspace. `HOME` and variables that a component, a harness or the relocation sets are not changed. The container target is unchanged.
- The workspace rule judges every binary of a component, not only the first, and each `PATH` hit by its path and by the file it resolves to (`readlink -f`): a binary whose every copy lies under the overmount home, such as the community base image's `python`, which exists only as `/sandbox/.venv/bin/python` and as the symlink `/usr/local/bin/python` into `/sandbox/.uv`, makes the component missing, and it is re-provisioned. A secondary binary whose first hit lies there while a copy outside exists gets a `workspace-path` notice but keeps the probed version, which comes from the primary binary; when that first hit is a symlink from outside the home into it, which stays first on the session `PATH`, a locked mise component is shadowed so that the mise shims come first. `ignored_paths` names such a symlink as `<path> -> <target>`.
- The probe records a new `env` fact (the base image's exported variables other than `PATH` that have at least one absolute colon-separated entry, plus the loader search paths and the shell startup variables whatever their value) and, per check, the hits and resolved targets of every binary (`bins`). The check hash covers the binaries. A component whose `provides` or installer `bins` holds anything but a bare command name now fails to load, naming the definition. The probe cache moves to format 4, so every image is probed again once.

### Field feedback fixes (feature 002-field-feedback-fixes)

Fixes for the eleven issues from the first real builds ([#1](https://github.com/sandcast-dev/sandcast/issues/1) to [#11](https://github.com/sandcast-dev/sandcast/issues/11)).

#### The image matches its inputs (#1, #2, #3)

- The lockfile decides tool versions: a mise component that the base image provides at a version other than the one `mise.lock` locks for the target platform, or at a version the probe cannot read, is planned as `shadow` and installed at the locked version; an equal version stays `skip`. There is no per-component opt-out. The delta records `locked_version`.
- The probe records every `PATH` hit of a component's primary binary. For the OpenShell target, a binary whose every hit lies under the overmount home of the base image (the registry entry's `overmount_home`, `/sandbox` by default) counts as missing and is re-provisioned to a persistent location, reported as a relocation notice of feature 003 (`reprovisioned`, or `hidden` when no definition or fragment can install it and it stays unresolved); when only the first hit lies there, another copy decides and its version counts as unknown. The delta records `ignored_paths`. The container target is unchanged.
- New plan notices with a stable `<kind>: <subject>: <message>` form, sorted after the other notices: `lockfile-shadow`, `unknown-version`, `workspace-path` (the first `PATH` hit of a tool lies under the overmount home while another copy decides), `home-rc-path` (container target only: a home rc file of the base image resets `PATH`; in OpenShell images no shell reads a home rc file, so none is reported) and `reference`. `sandcast build` repeats them in its report (`notices`).
- `sandcast components match` reports `pinned_versions` (value, file, `exact`, `range` or `channel`) from `go.mod`, `go.work`, `rust-toolchain.toml`, `rust-toolchain`, `.python-version`, `pyproject.toml`, `.nvmrc`, `.node-version`, `package.json`, `.tool-versions` and `mise.toml`, a `PINNED` table column, and `notes` for pin files it cannot parse. `.tool-versions` and `mise.toml` entries count as evidence.

#### Sessions get the curated shell (#11)

- `/etc/profile.d/sandcast-env.sh` replaces `/etc/profile.d/sandcast-mise.sh`. It exports every `MISE_*` setting and the component, harness and relocation environment (for example `RUSTUP_HOME`, `GOPATH`, `CLAUDE_CONFIG_DIR`, `ZDOTDIR`) and puts the mise shims first on `PATH`, followed for the OpenShell target by the base image's `PATH` directories beyond `/usr/local/bin:/usr/bin:/bin` (recorded by the probe as a new `path` fact; the probe cache moves to format 3), except directories under the overmount home, which the mounted workspace hides and which may hold untrusted project content: they never reach a session `PATH` nor the image `PATH` that OpenShell's default agent inherits, and neither does a `PATH` entry that is not absolute (`.`, `bin`, `~/.local/bin`), which resolves into the workspace as well (the plan writes the image `PATH` without them, filtering a component `PATH` the same way with a notice); the script drops every such entry from an inherited `PATH` once per session, before `_sandcast_path` runs, and exports `SANDCAST_PATH_STRIPPED` so that a child shell keeps a directory under the home the session put on `PATH` later, such as an activated virtual environment; the plan reports each left-out entry as a `workspace-path` notice, and a virtual environment there joins the `PATH` only when it is activated. Every entry point of an OpenShell session sources it before the shell is replaced: a login shell through `/etc/profile`, the shell hooks of feature 003 (the login hook and the block at the top of the system bashrc), the bash and sh launchers, and the global zshenv block. In bash the script also re-applies the shims through `PROMPT_COMMAND` and, for `bash -lc`, a self-removing `DEBUG` trap; that repair matters on the container target, where a directly started bash still reads the image home's rc files; in OpenShell images no shell reads a home rc file, so it only puts the shims first again after a curated rc that changed `PATH`.
- Every build, on both targets, removes the shell hooks of a previous sandcast build from the base image (the login hook file and the block at the top of the system bashrc) before it writes its own, so a container image layered on an OpenShell image does not keep them; removes the first layout's `/etc/profile.d/sandcast-mise.sh` when it carries sandcast's header; and removes a session environment script of a previous build when this build installs none, which is never the case for an image that uses mise tools, installed by this build or kept from a sandcast-built base (the script is written again instead). `build.log` records each removal.
- In a zsh image (`shell.program: zsh`, or a `zsh` component without a shell section), the shell hooks of feature 003 hand an interactive terminal session that OpenShell starts in bash to the curated zsh (`/bin/zsh -i`, or `zsh -l -i` for an interactive login bash), the final user's login shell is `/bin/zsh` for created and kept users, and the zsh new-user wizard is disabled. `SANDCAST_NO_SHELL_SWITCH=1` in the sandbox environment keeps bash: the hooks then start `bash --noprofile --norc -i` with the session environment, which reads no startup file from the workspace home either. An image whose base image ships zsh without zsh being the curated shell gets the zshenv block too: on the OpenShell target a zsh the user starts never reads a workspace `.zshrc`, on the container target it keeps the image home's own startup files. On the container target a zsh plan sets a kept user's login shell to `/bin/zsh` as well.
- The curated rc (`/opt/sandcast/zdotdir/.zshrc` or `/opt/sandcast/bashrc`, see feature 003) starts with two lines that re-apply the shims and mark the file as read.
- `sandcast verify` (and `build --verify`) always adds session checks for the OpenShell target: every component check runs again under OpenShell's cleared environment through `bash -lc`, `bash -i` and, with zsh, `zsh -il -c`, plus a startup check of the selected shell. The hooks replace these shells as in a real session, so `bash -i` runs the check in the curated shell (zsh, the bash launcher, or bash without startup files), which reads it from stdin with the same positional parameters, and no home rc file runs. Each session check first requires every binary of the component that resolves in the image environment to resolve through the session `PATH`; a binary that does not resolve there either is skipped and reported in `notes`. Results carry a `condition` and count toward the exit status; the console shows them in a `session checks` group.

#### The image reaches the gateway (#8, #9, #10)

- The build report adds `image_ref`, `sandbox_create` (`openshell sandbox create --from <ref>`), `pushed` and `digest`; `build.log` records the push. The engine reads the registry digest with `podman push --digestfile` or from docker's push output.
- `sandcast init` takes `--image name[:tag]`, `--platform` and `--push`, and explains that the default `localhost/<name>` works only with a local gateway that shares the engine's image storage.
- `sandcast manifest validate` reports `warnings` (console `warning:` lines) for a Docker Hub reference without a namespace; `valid` and the exit status are unchanged, and plan repeats it as a `reference` notice.
- Runtime notices that never enter the plan file: `emulation` (a component with the new `emulation_unsafe` field, set on `rust`, in a build whose platform differs from the engine host's architecture), `gateway` (a `localhost/` image while the active `openshell` gateway is remote; also in the `profiles import` report as `warnings`) and `docker-hub` (anonymous pull rate limits after a push to `docker.io`).
- New guide `docs/guides/cross-arch.md`: Rosetta in the podman machine, a remote amd64 podman connection (`CONTAINER_CONNECTION`, SSH identity limits, the socket-forward workaround, the macOS socket path limit) and CI.

#### Capture works from facts the binary reports (#3, #4, #5, #6, #7, #11)

- Manifest component entries can declare `bins` for components that no tier defines: verify checks them, the conflict check includes them, `sandcast promote` defaults `--bins` to them and then removes them from the manifest entry, and validation and plan reject `bins` on a tier-defined key.
- `sandcast harness discover` marks every skill and plugin `portable` (with a `reason` when not) and proposes plugins whose local marketplace directory is a git checkout with a remote, with a `remote` object (`url` without credentials, `unpushed_commits`, `uncommitted_changes`, `name_match`). Discovery reads local git state only and never fetches.
- Skill snippets run unchanged in sh, bash and zsh, remove their temporary file on every path and propagate the exit status of `sandcast`; a test runs every snippet under the three shells.
- The capture skill proposes exact pinned versions, asks where the image runs and passes `--image`, `--platform` and `--push` to init for a remote gateway, bases its copy offer on the portability marker, presents remote notes for proposed marketplace plugins, and loads a tool's own zsh completion before a kept `compdef` line whose plugin was removed. The build skill declares `bins` instead of adding symlinks.

#### Compatibility

- Probe cache format 3 (format 2 added binary paths and home rc facts, format 3 the base image `PATH`): the first plan after the upgrade runs one full re-probe per base image.
- Skill bundle 0.2.1 (0.2.0 described the session environment and pinned versions, 0.1.4 the bounded dotfile sources; 0.2.1 describes the merged shell model): `sandcast skills check` reports installed skills as outdated; run `sandcast skills install`.
- Images with `shell.program: zsh` now hand interactive terminal sessions from bash to zsh, and no OpenShell session reads a startup file from the workspace home. Set `SANDCAST_NO_SHELL_SWITCH=1` in the sandbox environment to stay in bash.
- Images with a base tool at another version than `mise.lock` now install the locked version and grow accordingly.
- The `engine.Engine` interface gains `HostArch`, and `Push` returns the registry digest.
- Pins unchanged: OpenShell v0.1.3, mise v2026.10.4, manifest schema 1, plan schema 1.

### Standalone build (feature 001-sandcast-standalone-build)

First release of the standalone sandcast tool (feature 001-sandcast-standalone-build).

### Core build (User Story 1)

- `sandcast init`, `manifest validate`, `base-images list`, `components list|show|refresh`, `lock`, `probe`, `plan`, `build`, `verify`, `profiles lint|export|import`, `version`.
- Base image probe cached by image digest and platform, with partial probes for new or changed components and `--no-cache`.
- Component tiers: shipped (25 components), remote registry with checksum-verified refresh, project components and promoted recipes.
- mise as the installer: generated `mise.toml`, `sandcast lock` through the host mise, locked installs into `/opt/mise` with shims on `PATH`.
- Deterministic build plan (`plan.yaml`), Containerfile assembled from fixed sections, two-pass build with the adapted profile set copied into the image and `io.sandcast.*` labels.
- OpenShell provider profiles: the 17 upstream examples vendored at v0.1.3, an overlay for npm, crates.io, the Go module proxy, GitLab and Claude Code subscription (OAuth) login, built-in lint mirroring v0.1.3, adaptation of `binaries` to resolved paths, and import through the `openshell` CLI at workspace or platform scope.
- Image-embedded OpenShell policy from the pinned default plus component needs; no network entries.
- Redaction of credential shapes in manifests, fragments and every build output.

### Capture and harnesses (User Stories 2 and 4)

- Skill bundle (`/sandcast-capture`, `/sandcast-build`) with `sandcast skills install|check` for Claude Code.
- `sandcast components match` for project, host, harness and always proposals; `sandcast manifest set-shell`.
- Claude Code adapter: discovery of MCP servers, plugins and skills with secrets replaced by placeholders, a `70-harness` section with the configuration in `/opt/sandcast/claude-code`, and generated `mcp-<name>` profiles for MCP endpoints no agent profile covers.

### Repair, promotion and container target (User Stories 3 and 5)

- `sandcast fragments list|write`, `sandcast learnings add`, `sandcast promote`; stored fragments are reused by non-interactive builds and reported as stale once a recipe covers them.
- `--target container`: no OpenShell policy or sandbox user conventions, and an `allowed-domains.txt` from the referenced profiles.

### Runtime home model and shell initialization (feature 003)

- The interactive environment now survives the OpenShell workspace mount over the home. Everything is baked outside the home and programs are pointed at it through environment variables: zsh sets `ZDOTDIR=/opt/sandcast/zdotdir` in the global zshenv, written to both `/etc/zsh/zshenv` (Debian and Ubuntu) and `/etc/zshenv` (other builds), and as image `ENV`, so it holds when a runtime clears the environment; bash uses a baked `/opt/sandcast/shell-login` launcher that runs `bash --noprofile --rcfile /opt/sandcast/bashrc` (without `--norc`, which would make bash ignore the rcfile) and is the login shell and `CMD`, also for a user kept from the base image (`usermod -s`, with a passwd fallback); any other login shell gets a baked `/opt/sandcast/sh-login` launcher that points `$ENV` at `/etc/profile.d/sandcast.sh` and execs a non-login `/bin/sh`. Both launchers drop `-l` and `--login` from the forwarded options (`-ilc` becomes `-ic`), so a caller that asks for a login shell (`su -l`, an editor's environment probe) cannot make the shell read a workspace `.profile` or `.bash_logout`, and the bash launcher keeps its rcfile. The bash launcher exports the pid guard the bashrc hook recognizes only when its bash will be interactive; a `shell-login -c 'cmd'` run removes it, so an interactive bash that the command execs with the same pid still goes through the hook. Because OpenShell starts `/bin/bash` itself after clearing the environment (`-i` for terminals, `-lc` for `sandbox exec`, `-l` for its default agent), OpenShell images also carry two hooks: `/etc/profile.d/zz-sandcast-shell.sh` replaces a login bash before it reads a home profile or logout file (keeping the command, arguments, options such as `-e`, `-u`, `-x` and `-o pipefail`, and the exit status; a script is passed after `--` and a renamed bash still reads its input) and redirects `HOME` for other POSIX login shells, and a block prepended to the system bashrc hands an interactive bash to the curated shell before it reads `~/.bashrc`. Both source the session environment script (`/etc/profile.d/sandcast-env.sh`, which carries the relocation variables), and in a zsh image export `SHELL=/bin/zsh` (the global zshenv too), so tmux and editor terminals that start `$SHELL` from the curated zsh get zsh rather than a bare nested bash. A hook block or `ZDOTDIR` export left by a previous sandcast build (a base image sandcast built, or a rebuild) is replaced, with a line in `build.log`, never kept, and the blocks and curated rc files of the pre-release spec 002 layout are removed from a layered base the same way. The build bakes the absolute path of the image's bash into the launcher, so an explicit `/bin/bash` handed to it by a hook never resolves bash through a `PATH` that the curated rc extended with the workspace `$HOME/bin`. When the curated shell cannot be executed, an interactive session prints one `sandcast:` line naming the target and the `/opt/sandcast` policy grant and continues in `bash --noprofile --norc` instead of ending with status 126. The image policy grants `/opt/sandcast` read-only. bash builds without a system bashrc (Fedora, RHEL) cannot be hooked for interactive non-login shells; the build guide lists this limitation.
- A startup file in the mounted workspace home (a committed `.zshrc`, `.bashrc` or `.profile`) is never auto-sourced, closing a code-execution vector for untrusted projects.
- New manifest `dotfiles` field: capture proposes a bounded host-home allowlist (git, starship, tmux, readline) and accepts explicit paths. Each dotfile is redacted and relocated outside the home to a location its tool reads natively (`/etc/gitconfig`, `/etc/tmux.conf`, `/etc/xdg/...`) or one named by a tool-specific variable (`STARSHIP_CONFIG`, `INPUTRC`; the baked inputrc includes `/etc/inputrc`). `XDG_CONFIG_HOME` is never set image-wide, so tools such as `gh` can still write their configuration. Colliding entries dedup deterministically (explicit wins) with a notice, except git's two files: `~/.config/git/config` and `~/.gitconfig` are merged into `/etc/gitconfig` in git's order, so both take effect and `~/.gitconfig` values win. Sources are bounded so a committed manifest cannot pull host secrets into an image: from the home only allowlist entries and, under `~/.config`, the configuration of known tools (`git/`, `starship.toml`, `nvim/`, `helix/`, `tmux/`, `alacritty/`, `kitty/`, `wezterm/`, `ghostty/`, `bat/`, `ripgrep/`; the rest of `~/.config` holds credential stores no redactor recognizes reliably and is refused, with a notice that names the bound), otherwise only files that resolve inside the project; credential stores (`.ssh`, `.aws`, `.gnupg`, `.kube`, `.docker`, `.config/gh`, `.config/sops`, `.config/op`, `.config/gcloud`, `.config/containers`, `.config/rclone`, `.config/hcloud`, `.config/doctl`, `.config/wrangler`, `.config/helm/registry`), `.netrc`, history files and credential-looking names in any path segment are refused without regard to case, before and after following symlinks; only regular files up to 256 KiB are read. The redactor also recognizes age secret keys (`AGE-SECRET-KEY-1...`). A generic dotfile keeps the part of its source path below a `.config/` segment wherever that segment sits, so a project copy such as `dotfiles/.config/nvim/init.lua` lands at `/etc/xdg/nvim/init.lua`, where XDG consumers search. Capture proposes an allowlist entry only within the same bounds (the whole path is resolved, so a symlinked `~/.config` that leaves the home is caught), reports an entry it cannot check (an unreadable parent directory) instead of treating it as absent, and `sandcast components match` reports a host home it cannot determine instead of proposing nothing silently. An entry outside the bounds, missing or unreadable, or whose relocation target would carry shell metacharacters, is skipped with a notice rather than baked.
- The plan reclassifies a base-image tool found only under the overmount home as missing and re-provisions it to a persistent location, reporting every relocation and re-provision as a notice. The decision is made at plan time from the probe's `PATH` hits (cache format 3, see above). The plan fails when anything it bakes or declares would lie under the overmount home: shell files, dotfile targets, component and harness directories, and component, harness and fragment policy paths.
- A registry entry may set `overmount_home` (openshell entries only, default `/sandbox`): the `WORKDIR` sandcast writes, which the OpenShell podman driver mounts the workspace over (the Kubernetes driver of v0.1.3 always mounts at `/sandbox`, so another value is for the podman driver only, and the plan prints a notice). The plan records the effective value as `base_image.overmount_home`, which the `WORKDIR`, the workspace directory, the re-provisioning and the guard all use. A well-known system directory, or a path below one (except a subdirectory of `/home`), is refused, because the build hands the workspace directory to the final user.

### Pins

- OpenShell v0.1.3 (commit e1f3c82c): vendored example profiles, profile lint rules, default sandbox policy, `openshell` CLI for the import step, gateway image `ghcr.io/nvidia/openshell/gateway:0.1.3` for `make test-gateway`.
- mise v2026.10.4 inside images; host `mise` 2026.9.16 or newer for `sandcast lock`.
- Remote component registry v0.1.0.
- Manifest schema version 1, plan schema version 1, skill bundle 0.2.1.

### OpenShell pin refresh v0.1.2 to v0.1.3

- Re-vendored the upstream provider profiles from OpenShell v0.1.2 (commit 6648bd0c) to v0.1.3 (commit e1f3c82c). The 16 existing profiles are byte for byte identical; `oci-genai` is new, for 17 in total.
- Default sandbox policy moved from `policy/default-v0.1.2.yaml` to `policy/default-v0.1.3.yaml`; `restrictive_default_policy()` content is unchanged between the two releases.
- Ported the v0.1.3 stable profile validation into `internal/profile`: credential names and token_grant endpoint and audience-override selectors must be free of control characters; a token_grant endpoint may not use protocol `sql` or `tls: skip`; `2026-07-28` joins the supported MCP protocol revisions (the default revision stays `2025-11-25`); and a null value at a schema-declared object path is rejected before typed decoding.
- Relaxed the `sandcast profiles import` version check: it now accepts any `openshell` CLI release on the pinned minor line (any `0.1.x` for the v0.1.3 pin, pre-release suffixes included) instead of an exact match, so a future patch release needs no code change.
- Deferred to a follow-up: the experimental `ProviderFileProfile` (`files`) feature and the token_grant audience-override to endpoint binding-conflict checks, both of which upstream marks as subject to change.

### Probe watchdog (#16)

- Each probe and verify check is bounded on busybox and coreutils images alike. busybox `timeout(1)` signals only the check's own shell, so a process the check started kept the output pipe open past the limit. When `timeout(1)` is missing or is not coreutils and `setsid(1)` and `sleep(1)` exist, each check now runs in its own session and a watchdog sends `SIGTERM` to the whole process group after the limit; the watchdog reports that it fired, so a check that traps `SIGTERM` is still marked as a timeout (exit 143). Images with `setsid` and `sleep` but no `timeout(1)` now get the limit and the timeout marking. On the coreutils path `timeout(1)` runs as a background job. On both paths whatever is left of the check's process group after its shell exits is killed with `SIGKILL`, so it cannot hold the output open.
- The integration job runs on ubuntu-26.04 (podman 5) and fails early on older podman, whose 4.9.3 rejects heredoc `RUN` instructions.

### Build push override

- `sandcast build --push=false` now skips the push of a target with `push: true`. The `--push` flag overrides the target field `push` whenever it is given; without the flag the target field decides. Before, the two were combined with a logical or, so a manifest with `push: true` always pushed.

### Dotfile read race (#17)

- A manifest dotfile is now read from the file whose resolved path passed the containment and denylist checks. The reader opens the resolved path one component at a time without following symlinks (`openat` with `O_NOFOLLOW`), and checks the type and size on the open descriptor. A file or a parent directory that is replaced by a symlink between the checks and the read is skipped with the notice "changed while it was read" instead of being followed. This holds even when the symlink stays inside the home, for example one pointing to `~/.ssh/id_ed25519`. The directories on the way are opened for search only (`O_PATH` on Linux, `O_SEARCH` on darwin), so like before they need execute permission and not read permission. The file type is checked before the file is opened, so a socket, FIFO or device node is skipped as "not a regular file" without being opened. The opened file must be a regular file with the checked device and inode, so a file renamed or hard-linked over the dotfile, or a FIFO or device put in its place, between the check and the open is skipped as "changed while it was read" too. The notice names the path component that changed. `golang.org/x/sys` v0.47.0 is a new dependency, which raises the `go` directive in `go.mod` from `1.25` to `1.25.0` (same meaning).

### mise shims ignore project mise files (002 T059)

- The image sets `MISE_OVERRIDE_CONFIG_FILENAMES=/etc/mise/mise.toml` and `MISE_OVERRIDE_TOOL_VERSIONS_FILENAMES=none` in the `30-mise` layer and in the session environment script, so a shim run inside a project with a `mise.toml`, `.mise.toml`, `.mise/config.toml` or `.tool-versions` keeps the image configuration. Before, a project pin missing from the image lockfile made every shim print `mise WARN ... is not in the lockfile`, and a pin of another version of an image tool left its shim with no version (`mise ERROR No version is set for shim`). `MISE_ENV` still selects a `mise.<env>.toml` when a user sets it.
- `sandcast verify` adds the session check `session.mise.project-config` for the OpenShell target when mise installs a checked component: the first such component check runs in a login bash from a project directory that pins every image tool to a version the lockfile lacks, and fails on any `mise WARN` or `mise ERROR` line other than mise's update notice.
