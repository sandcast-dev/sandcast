# sandcast Guide Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. The steps of a page task are the steps of `page-procedure.md`; the steps of a diagram task are the steps of the `guide:diagrams` skill. Tasks 1 and 2 list their own steps.

**Goal:** A source-verified Antora guide in `docs/guide` that takes a developer from a project directory to a running OpenShell sandbox, and gives a platform engineer and both readers a complete reference.

**Architecture:** 26 AsciiDoc pages in four sections, two diagrams, one example project (`greeter`) whose real output is captured once and quoted everywhere. All pages exist as stubs from Task 1, so cross-references resolve from the start.

**Tech Stack:** Antora 3.2 through `make site`, the cc-guide toolkit (`make check`), Excalidraw for diagrams, the pinned sandcast binary with podman for the example run.

**Spec:** `docs/guide/spec.md`

## Global Constraints

- Guide: "sandcast Guide", format `antora`, rigor `standard`, cc-prose present (write with the section voice profiles and run the prose check).
- Baseline (captured 2026-12-23); every statement is verified at these commits, never at a branch head:

  | Source | Ref | Commit |
  |---|---|---|
  | sandcast | main | a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649 |
  | openshell | v0.1.13 | 18fae6bd0f145b6dcff94069478f2f5163e4f3de |
  | mise | v2026.10.4 | 96cca90d3e55519a47cffa0cb99baa4c3d3ecca3 |

- Baseline values available to pages (never type versions or commits of the sources): `<id>-repo`, `<id>-commit`, `<id>-commit-short`, `<id>-blob`, `<id>-tree` for `sandcast`, `openshell` and `mise`, plus `baseline-date` and `baseline-sources`.
- Change requests documented as experimental: none. Pull requests 33 and 34 are out of scope.
- Personas and their entry pages: Developer (`developer/index`), Platform engineer (`platform/index`).
- Sections and voices: Overview (concepts), Developer guide (technical), Platform guide (technical), Reference (reference).
- Every page starts with a source block after the title; entries are `<source-id>:<path>[:<lines>]`, `url:<url>`, or (start page and section overview pages only) `why:<slot>@<fingerprint>` for the reader's situation, payoff, and use-case situations from the approved Why card (`uv run tools/guide/sources.py why problem outcome use-cases` prints them; product facts never cite the card). Facts without a pinned source stay out of the page.
- Inputs are hints, never proof. Registered inputs: `website` (landing page texts, for positioning and wording). There are no confidential inputs, no confidential terms and no internal part.
- No em dash or en dash characters in any file.
- References to upstream issues, pull requests, and tickets are always links (`style-rules.md` has the forms), never plain `#<n>` or `owner/repo#<n>`.
- AsciiDoc, one sentence per line; source block as `// Sources:` lines; expectations as `// expect:`; baseline values as `{<name>}` (listings need `subs="attributes+"` and no `${VAR}`); images `image::<name>.svg["<alt>",role=expand]` with quoted alt text; pages under `content/modules/ROOT/pages/`.
- Admonitions: only NOTE, TIP, IMPORTANT, WARNING, CAUTION, with their fixed meanings (see `page-procedure.md`).
- Task pages: a why-paragraph, numbered steps with copy-paste commands, `Check:` lines with expectations.
- The start page and the section overview pages follow `overview-contract.md`: why before how, the spec's `## Why` card as their content, every product defined from its own pinned source, and the cold-reader test with its first-screen checks as their review gate.
- Read every pinned source in the directory printed by `uv run tools/guide/fetch.py where <source-id>`, never in the working tree of a repository. The live sandcast checkout holds unmerged work.
- Diagrams follow the diagrams skill. Every label, arrow, and frame is a claim with a source in the diagram's claims file (`diagrams/<name>.claims.yaml`); where a product runs its parts comes from its own architecture documentation at the pinned version. Palette: platform gray (`#e9ecef`/`#495057`), governance orange (`#ffe8cc`/`#e8590c`), admin red (`#ffe3e3`/`#c92a2a`), user blue (`#d0ebff`/`#1971c2`); text and legends `#495057`.
- Run every command from the guide project root with path arguments; never `cd` into `.guide/cache/`. Do not assign shell variables that the same command uses; write paths out.
- Containers: `podman`, never `docker`. Python packages: `uv`, never pip.
- **Commit messages carry no trailer of any kind** (no `Assisted-By`, no `Co-Authored-By`). This replaces the trailer named in `page-procedure.md`, because the author's global rules forbid it. Local commits only; nobody pushes.
- **Research notes** are in `.guide/runs/2026-12-23-create/research/`: `core-build.md`, `capture.md`, `openshell-profiles.md`, `configuration.md`. A task names them as "Notes: <file> <sections>". They hold the exact source lines for each fact. They are a map, not a source: open the cited line before you use a fact, and cite the pinned source.
- **Code wins over prose.** The files in the sandcast `docs/` directory, its README and its CHANGELOG are claims. Where the notes mark a claim as refuted, the page states what the code does and does not mention the old claim.
- **Example output** is in `.guide/runs/2026-12-23-create/example/output/` (Task 2, listed in its `INDEX.md`). A page quotes only that output or messages from the code. The only allowed edits: replace the absolute project path with `~/greeter`, and cut lines with `...`. Say where output varies (versions, digests, timings).
- **Example project:** `greeter`, image `quay.io/<user>/greeter` in the text (`quay.io/example/greeter` in captured output).
- **Not run:** pages 8, 15, 17, 18, 19 and 20 of the spec carry one NOTE near the top that says which steps were verified against the source and not by a run.
- **Terms:** "workspace" is the OpenShell gateway workspace; the directory mounted at `/sandbox` is "the sandbox directory". No contractions. More terms in `styleguide.md`.
- Link to a page that is still a stub, never to a section anchor inside it.

## Review Focus

The inputs and conditions most likely to break a reader's run. The named task pins each with a content rule.

1. The host has a mise release newer than the lockfile format sandcast reads: the reader gets the workaround before the first `lock` (Task 9, Task 17).
2. The gateway runs on amd64 and the laptop builds arm64: the reader sets the platform before pushing (Task 12, Task 19).
3. The reader copies the `sandbox create` line that `build` prints and gets a sandbox without network access (Task 12, Task 24).
4. CI builds without the files from the laptop's home directory and still succeeds (Task 13, Task 22).
5. `build --verify --push` publishes an image that then fails verification (Task 22).

---

### Task 1: Page skeleton and navigation

**Files:** Modify `content/modules/ROOT/nav.adoc`, `content/modules/ROOT/pages/index.adoc`, `guide-rules.yaml`. Create the 25 other pages of the spec's page list.

- [ ] **Step 1:** Create every page of the spec's "Pages" section at its path with its title, the header line `:guide-no-sources:`, and `// STUB` as the first body line, followed by one sentence that says what the page will cover.
- [ ] **Step 2:** Write `nav.adoc` as one list: top-level items `* Overview`, `* xref:developer/index.adoc[Developer guide]`, `* xref:platform/index.adoc[Platform guide]`, `* Reference`, with the pages as `**` items in spec order. No `.Title` lines.
- [ ] **Step 3:** Set these global rules in `guide-rules.yaml`, for the glob `content/modules/ROOT/pages/**/*.adoc`: forbid `/Users/`, `\bdocker (build|run|push|pull)\b`, `facts/`, `mise\.run installer`.
- [ ] **Step 4:** Run `make check` and `uv run tools/guide/check.py --structure`. Expected: both pass.
- [ ] **Step 5:** Commit `docs(guide): add the page skeleton`.

### Task 2: Example run of greeter

**Files:** Create everything below `.guide/runs/2026-12-23-create/example/` (git-ignored, nothing is committed).

**Produces:** `greeter/` (the project), `output/<nn>-<step>.txt` (command line, output, exit code), `output/INDEX.md` (one line per file: command, exit code, what it shows, which spec page needs it), and `greeter-files.md` (the final `go.mod`, `main.go`, manifest, component, fragment and recipe for quoting).

**Isolation:** Set `HOME` to `.guide/runs/2026-12-23-create/example/home` for every sandcast command except `plan`, `probe`, `build`, `verify` and `promote`, which need the real podman connection and get `SANDCAST_CACHE_DIR` and `SANDCAST_CONFIG_DIR` inside the example directory instead. Never write to the real `~/.claude`, `~/.config/sandcast` or the sandcast cache of the user. Never push. Never contact a gateway: set `OPENSHELL_GATEWAY_ENDPOINT` and `OPENSHELL_GATEWAY` to nothing and keep `openshell` out of the `PATH` for `build`.

- [ ] **Step 1:** Record `podman images` as `output/00-images-before.txt`. Clone the pinned commit from `.guide/cache/sandcast.git` into `example/src` and run `make build` there. Capture `sandcast version`.
- [ ] **Step 2:** Create `greeter/`: `go.mod` (module `example.com/greeter`, an exact Go version `x.y.z`, `rsc.io/quote v1.5.2`), `go.sum`, `main.go` that prints `quote.Go()`.
- [ ] **Step 3:** Capture `init --image quay.io/example/greeter`, `components match`, `components match --json`, `base-images list`, `components list`, `components show go`.
- [ ] **Step 4:** Edit the manifest: components `go`, `starship`, `fzf` with exact versions, harness `claude-code`, shell `zsh` with a short rc and `shell.components`. Capture `manifest validate`.
- [ ] **Step 5:** Capture `lock` with the installed mise and no lockfile (it is expected to fail with the lockfile format message), then the workaround (`lockfile_version = 3` as the only line of `.sandcast/mise.lock`), then `lock`, then `lock --platform linux/arm64,linux/amd64`, then `lock --bump`.
- [ ] **Step 6:** Capture `plan`, a second `plan` (cache hit), and `build --verify`. Keep the generated `Containerfile`, `policy.yaml`, `profiles/index.yaml`, the image labels (`podman inspect`), and `podman run --rm` with `go version` through a login shell.
- [ ] **Step 7:** Component and fragment: add `just` as a project component with the mise installer, and `hadolint` through `fragments write` (release binary with a pinned URL and sha256 for the build platform). Capture `components list --tier project`, `lock`, `build --verify`, `fragments list`, `promote hadolint --yes`, the recipe, and the build after the promotion.
- [ ] **Step 8:** Add a `container` target and capture `build --target container --verify`, `allowed-domains.txt`, and a `podman run` of that image.
- [ ] **Step 9:** Provoke and capture these failures, restoring the project after each: unknown manifest field; `image` with a tag; `plan` without a lockfile; a changed version without a new lock; `build` with an unresolved component; `verify` in a fresh copy without `build/`; `manifest vaildate` (mistyped) and `sandcast bild` with their exit codes; a version range such as `">=1.25"` in the manifest followed by `lock`; a component file with a path below `/sandbox`.
- [ ] **Step 10:** Capture `skills install` and `skills check` with the isolated home, `profiles lint`, and `profiles export --image` of the built image.
- [ ] **Step 11:** Remove the images that are not in `output/00-images-before.txt`, and list what was removed. Write `INDEX.md` and `greeter-files.md`.
- [ ] **Step 12:** Report every observed result that differs from the research notes, with the file name of the output.

### Task 3: Diagram capture-to-sandbox

**Diagram:** `capture-to-sandbox`, shown on `index.adoc` and `how-it-works.adoc`. Follow the `guide:diagrams` skill, including the claims file.

**Shows:** left to right, how a project becomes a sandbox. Project files, host tools and shell (user blue) go into the capture skill in Claude Code, which writes the manifest. `sandcast lock` with mise writes the lockfile. The committed files (user blue, one frame) go into the sandcast binary, which probes the base image and builds with podman (platform gray). Two outputs: the sandbox image, and the adapted provider profiles (governance orange). The gateway (admin red) receives the profiles through `openshell` and starts the sandbox from the image.

**Source hints:** sandcast:README.md:9-15; sandcast:internal/fsutil/layout.go:11-23; sandcast:internal/probe/probe.go:31-127; sandcast:internal/build/build.go:115-307; sandcast:internal/mise/lockcmd.go:134-300; sandcast:internal/gateway/openshell.go:239-282; openshell:docs/how-it-works/gateways/overview.mdx:11-19. The image reaches the gateway through a registry or shared engine storage: openshell:docs/how-it-works/sandboxes/overview.mdx:201-216.

### Task 4: Diagram network-access

**Diagram:** `network-access`, shown on `network-access.adoc`. Follow the `guide:diagrams` skill, including the claims file.

**Shows:** two inputs form the effective policy: the policy file in the image (filesystem and process rules, no network rules) and one rule per attached provider (endpoints and binaries from its profile). Below, one request: a tool in the sandbox asks for a destination, the check matches destination and executable (or a parent process), and allows or denies. Governance orange for policy and profiles, admin red for the gateway, user blue for the tool.

**Source hints:** Notes: openshell-profiles section 6. openshell:crates/openshell-supervisor/src/lib.rs:3137-3170; openshell:crates/openshell-server/src/grpc/policy.rs:3627-3692; openshell:docs/how-it-works/policies/overview.mdx:69-80; openshell:crates/openshell-supervisor-network/data/sandbox-policy.rego:91-172; sandcast:internal/policy/policy.go:148-158.

### Task 5: How sandcast works

- **Page:** `how-it-works.adoc`. Voice concepts. Persona both. Not internal.
- **Outline:** Two halves, capture and build, and the files between them (diagram `capture-to-sandbox`). The probe of the base image. The plan and its four actions. The two passes and why the profiles need the finished image. Verify. What a rebuild reproduces and what it does not.
- **Facts:** Notes: core-build sections 2 (table of files), 3 and 4 (CI, items 1 to 4); capture 2.1 to 2.5. `build` plans again: sandcast:internal/cli/build.go:68. Lockfile decides over the base image: sandcast:internal/plan/delta.go:142-164. Moving base tag: sandcast:base-images.yaml:13-16.
- **Rules:** require `image::capture-to-sandbox\.svg`, `mise\.lock`, `not pinned|moving tag`; require_order `[Pp]robe`, `[Pp]lan`, `[Vv]erif`.

### Task 6: OpenShell and network access

- **Page:** `network-access.adoc`. Voice concepts. Persona both.
- **Outline:** The six OpenShell terms in plain words. Who does what: sandcast writes, the gateway stores and composes, the supervisor outside the sandbox decides (openshell:docs/about/architecture.mdx:41-44,81-92), and the sandbox only reports what a program tries to do. How the effective policy is formed (diagram `network-access`). Importing grants nothing until a provider is attached. Child processes share the access. What replaces the policy of the image.
- **Facts:** Notes: openshell-profiles sections 1 and 6. Ancestors: openshell:crates/openshell-supervisor-network/data/sandbox-policy.rego:147-172. Overrides: openshell:docs/how-it-works/policies/manage-policies.mdx:44-67, openshell:docs/how-it-works/policies/overview.mdx:82-88.
- **Rules:** require `image::network-access\.svg`, `provider profile`, `OPENSHELL_SANDBOX_POLICY`; forbid `only the agent (may|can) reach`.

### Task 7: Developer overview

- **Page:** `developer/index.adoc`. Voice technical. Follows `overview-contract.md`.
- **Outline:** The developer's situation and payoff from the Why card. The path in order (install, capture or without an agent, start a sandbox) and the pages for later. What the developer needs from a platform engineer: a gateway, a registry, access to a workspace.
- **Facts:** The definitions of sandcast and OpenShell from the Why card sources. Prerequisites: Notes: core-build section 1, openshell-profiles section 2.
- **Rules:** require `why:problem@`, `why:outcome@`, `xref:developer/install\.adoc`, `xref:developer/capture\.adoc`, `xref:developer/run-sandbox\.adoc`.

### Task 8: Platform overview

- **Page:** `platform/index.adoc`. Voice technical. Follows `overview-contract.md`.
- **Outline:** The platform engineer's situation (use case 3) and payoff. What to provide, in order: gateway and image delivery, base image, profiles, CI. Which decisions affect the developers.
- **Facts:** Definitions as in Task 7. Division of work: sandcast:internal/gateway/openshell.go:239-282, openshell:docs/how-it-works/gateways/overview.mdx:11-19.
- **Rules:** require `why:use-cases@`, `xref:platform/gateway\.adoc`, `xref:platform/profiles\.adoc`, `xref:platform/ci\.adoc`.

### Task 9: Install sandcast

- **Page:** `developer/install.adoc`. Voice technical. Persona Developer.
- **Outline:** Requirements table. Build from source at the baseline commit. The release binaries and their older OpenShell pin. podman 5 and how to check it. mise: which releases work, the known good release, the workaround for newer ones. Install and check the skills, scopes, the trap of an outdated project copy.
- **Facts:** Notes: core-build section 1 (all, including "The mise upper bound"); capture section 1. Lockfile format 3: sandcast:internal/mise/lock.go:12-14,94-108, mise:src/lockfile.rs:82. Release: url:https://github.com/sandcast-dev/sandcast/releases/tag/v0.1.0. Open issue: url:https://github.com/sandcast-dev/sandcast/issues/32.
- **Example output:** version, skills install and check, the failed and the working `lock`.
- **Rules:** require `make build`, `lockfile_version = 3`, `sandcast skills (install|check)`, `podman version`, `v0\.1\.3`; forbid `go install github`.

### Task 10: Capture your first project

- **Page:** `developer/capture.adoc`. Voice technical (tutorial). Persona Developer.
- **Outline:** What capture does and does not do. The seven steps of `/sandcast-capture` for `greeter`: the question, the recommended answer, what is written when. Review the result: evidence, pins, corrections, running it again. Then lock, plan, build with a short explanation and a link to the page without an agent for the details.
- **Facts:** Notes: capture section 2 (steps table, 2.2, 2.13, 2.19 to 2.23). sandcast:skills/capture/SKILL.md:24-384.
- **Rules:** require `/sandcast-capture`, `sandcast lock`, `sandcast build --verify`, `PINNED`; forbid `six steps`.
- **Note:** The interactive capture was not run. The page describes the questions and shows no transcript.

### Task 11: Build without an agent

- **Page:** `developer/without-agent.adoc`. Voice technical. Persona Developer.
- **Outline:** `init`, `components match`, edit the manifest, `manifest validate`, `lock`, `plan`, `build --verify` for `greeter` with real output. Reading the plan table: actions, implicit components, notices. `build` plans again and does not take over flags. Run a tool in the image. Last section: a plain container image from the same manifest, with `allowed-domains.txt`.
- **Facts:** Notes: core-build sections 2, 3 (implicit components) and 6; capture section 8.
- **Rules:** require `sandcast init`, `manifest validate`, `--target container`, `allowed-domains\.txt`; require_order `sandcast init`, `sandcast lock`, `sandcast plan`, `sandcast build`.

### Task 12: Start a sandbox

- **Page:** `developer/run-sandbox.adoc`. Voice technical. Persona Developer. Carries the "not run" NOTE.
- **Outline:** What must exist (gateway, `openshell` 0.1.x, a registry). Platform of the gateway. Push the image, and when `localhost/greeter` is enough. Import the profiles. One provider per profile, with the key from the environment. Create the sandbox with `--from` and `--provider`. Upload the project, open a shell with `sandbox exec`, a smoke test, download results. Clean up. Why the command that `build` prints has no network access.
- **Facts:** Notes: openshell-profiles sections 2, 4, 5. Upload: openshell:crates/openshell-cli/src/main.rs:1554-1577,1905-1960, openshell:docs/how-it-works/sandboxes/overview.mdx:86-93,977-1053. Exec: openshell:crates/openshell-cli/src/main.rs:1857-1903. Every command line is checked against that file.
- **Rules:** require `openshell provider create --name`, `openshell sandbox create .*--from`, `--provider`, `openshell sandbox upload`, `openshell sandbox exec`, `--platform`; forbid `sandbox connect.*bash -i`.

### Task 13: Bring your shell and dotfiles

- **Page:** `developer/shell-and-dotfiles.adoc`. Voice technical. Persona Developer.
- **Outline:** Who curates (the skill, not the binary). What is removed, kept and rewritten, with a before and after. `shell.components` and what happens to an unknown key. Dotfiles: which are accepted, single files, where they land, `/etc/xdg` depends on the tool. What changes on another machine or in CI. The project's own `.zshrc` is not read in the sandbox.
- **Facts:** Notes: capture section 3; core-build section 3 (home model, workspace startup files). Before and after: sandcast:tests/fixtures/reference-project/.zshrc:1-28, sandcast:tests/fixtures/reference-project/expected-manifest.yaml:13-44.
- **Rules:** require `shell\.components`, `sandcast manifest set-shell`, `/etc/gitconfig`, `skipped`, `CI`.

### Task 14: Claude Code and secrets

- **Page:** `developer/claude-code.adoc`. Voice technical. Persona Developer.
- **Outline:** The difference between the component and the harness entry. MCP servers, plugins and skills, and their limits (plugins are not pinned, `npx` needs `node`, skills from home or behind symlinks). What is not carried over. Secrets: placeholders, which references are accepted where (table), what is refused, which short values are missed, how a header credential arrives at runtime.
- **Facts:** Notes: capture sections 4 and 5. Only the header case is given as a recipe (spec, decided question 4); subscription login as decided question 5.
- **Rules:** require `harnesses:`, `not carried over|does not carry over`, `SANDCAST_SECRET_`, `12 characters`, `claude-code-subscription`.

### Task 15: Add a tool sandcast does not know

- **Page:** `developer/unknown-tools.adoc`. Voice technical. Persona Developer.
- **Outline:** Which way for which tool (decision table: component file, fragment, `/sandcast-build`). Worked component `just`. Worked fragment `hadolint`. What the build skill adds: repair and learnings. Promotion and what a recipe lacks. What to commit.
- **Facts:** Notes: capture section 7; configuration sections 3.7 and 4.
- **Rules:** require `\.sandcast/components/`, `sandcast fragments write`, `sandcast promote`, `/sandcast-build`, `sha256`, `learnings\.yaml`.

### Task 16: Update tools and rebuild

- **Page:** `developer/update-tools.adoc`. Voice technical. Persona Developer.
- **Outline:** What the lockfile fixes. `lock --bump`. Changing a version, valid selectors (exact, prefix, `latest`; no ranges). All platforms in one command and what happens otherwise. Pinning the base image digest. What each cache does. After a rebuild: import changed profiles with `--update`, and existing sandboxes keep their policy.
- **Facts:** Notes: core-build section 2 (lock, caching); configuration 1.3 (selectors) and 6; openshell-profiles section 6 (timing).
- **Rules:** require `sandcast lock --bump`, `linux/amd64,linux/arm64|linux/arm64,linux/amd64`, `@sha256:`, `--update`.

### Task 17: Fix a failed build

- **Page:** `developer/fix-builds.adoc`. Voice technical. Persona Developer.
- **Outline:** Where to look first (exit code, `build.log`, the debug image). By stage: lock, manifest and plan, pass 1, credential scan, verify. Each entry: the message, the cause, the fix. Notices that need no action.
- **Facts:** Notes: core-build section 5 (all tables). Prefer messages that the example run captured.
- **Rules:** require `unsupported mise lockfile format version`, `lockfile_version = 3`, `build\.log`, `sandcast-debug`, `credential-shaped values`, `session PATH`.

### Task 18: Prepare the gateway and deliver images

- **Page:** `platform/gateway.adoc`. Voice technical. Persona Platform engineer. Carries the "not run" NOTE.
- **Outline:** What sandcast needs from a gateway; installing one is documented by OpenShell. CLI version check. One workspace per project, with the roles needed to import. How the CLI selects gateway and workspace, in order of precedence. Registry push, pull secrets on Kubernetes, shared engine storage. When the `localhost/` warning stays silent. The missing local drivers in the v0.1.13 packages.
- **Facts:** Notes: openshell-profiles sections 2 and 4 (version check, both bug candidates, "current workspace"). Workspaces: openshell:crates/openshell-cli/src/main.rs:2622-2682, openshell:docs/how-it-works/workspaces.mdx:11-68.
- **Rules:** require `OPENSHELL_GATEWAY_ENDPOINT`, `openshell workspace create`, `Workspace Admin`, `podman push|--push`; forbid `current workspace`.

### Task 19: Build for another architecture

- **Page:** `platform/other-architectures.adoc`. Voice technical. Persona Platform engineer. Carries the "not run" NOTE.
- **Outline:** How the platform is chosen, and that it follows the machine running sandcast. Lock for the target platform. The emulation notice and what its absence means. Rosetta. A remote podman host for build and verify.
- **Facts:** Notes: core-build section 4 (platform, Rosetta, remote host). Rosetta default: cite the podman documentation as `url:` or leave the default out.
- **Rules:** require `--platform linux/amd64`, `CONTAINER_CONNECTION|CONTAINER_HOST`, `emulation`; forbid `by default for .?applehv`.

### Task 20: Provide a base image

- **Page:** `platform/base-images.adoc`. Voice technical. Persona Platform engineer.
- **Outline:** The shipped entries. What a base image must offer. Use one without a registry entry. The user registry file with an example and the merge rules. Why a committed manifest contains the full reference. `overmount_home`. Pin a digest.
- **Facts:** Notes: configuration section 2; core-build section 3 (final user, tools below `/sandbox`).
- **Rules:** require `base-images\.yaml`, `SANDCAST_CONFIG_DIR`, `overmount_home`, `full reference`.

### Task 21: Manage provider profiles

- **Page:** `platform/profiles.adoc`. Voice technical. Persona Platform engineer. Carries the "not run" NOTE for the import.
- **Outline:** Tiers and which component uses which profile. Adaptation and flagged profiles. Write and lint a project profile and refer to it from a component. Import: dry run, conflicts, `--update`, `--suffix`, scopes. The conflict with a platform profile of the same id and its workarounds. The Claude subscription profile. Remove profiles.
- **Facts:** Notes: openshell-profiles sections 3, 4 and 7 (lint messages); configuration 3.7.
- **Rules:** require `sandcast profiles lint`, `--dry-run`, `--suffix`, `--scope platform`, `flagged`, `openshell profile delete`; forbid `profile import --from \.sandcast`.

### Task 22: Build in CI

- **Page:** `platform/ci.adoc`. Voice technical. Persona Platform engineer. Carries the "not run" NOTE for the workflow.
- **Outline:** What the repository must contain. A complete GitHub Actions workflow: check out, build sandcast from the baseline commit, log in to the registry, `build --verify --push=false`, then `podman push`. Runner images with podman 5. What the job does not need (mise, an agent, `openshell`). What differs from a laptop build. Check exit codes in scripts.
- **Facts:** Notes: core-build section 4 (CI) and section 2 (push before verify); configuration 7.3 (exit codes) and 8.3. Runner images: url:https://github.com/actions/runner-images.
- **Rules:** require `--push=false`, `podman push`, `ubuntu-26\.04|ubuntu-latest`, `~/\.gitconfig|home directory`; forbid `ubuntu-24\.04`, `build --verify --push$`.

### Task 23: Fix import errors and network denials

- **Page:** `platform/network-denials.adoc`. Voice technical. Persona Platform engineer. Carries the "not run" NOTE.
- **Outline:** Import messages. Provider messages. A denied connection step by step: is a provider attached, what is the effective policy, which executable, which destination. Reading the logs without hiding the denials. What replaces the policy of the image.
- **Facts:** Notes: openshell-profiles section 7 (all tables) and section 6 (overrides).
- **Rules:** require `openshell policy get .*--full`, `policy_denied`, `credential_endpoint_mismatch`, `openshell logs`, `--level warn`.

### Task 24: Commands

- **Page:** `reference/commands.adoc`. Voice reference. Persona both. Skip the prose check (tables).
- **Outline:** Global flags. Exit codes. One section per command: purpose, arguments, flags with defaults, what it writes, exit codes that differ, JSON keys. Notes for scripts. In the section for `build`: the push happens before verify, and the printed `sandbox create` line attaches no provider.
- **Facts:** Notes: configuration section 7 (all); capture section 6; openshell-profiles section 4.
- **Rules:** require `sandcast init`, `sandcast manifest set-shell`, `sandcast base-images list`, `sandcast components match`, `sandcast lock`, `sandcast probe`, `sandcast plan`, `sandcast build`, `sandcast verify`, `sandcast profiles export`, `sandcast harness discover`, `sandcast skills check`, `sandcast fragments write`, `sandcast promote`, `sandcast learnings add`, `sandcast version`, `130`.

### Task 25: Manifest

- **Page:** `reference/manifest.adoc`. Voice reference. Skip the prose check.
- **Outline:** A complete example. One table per object: field, type, required, default, rules, and which command checks it. Loading rules: unknown fields, comments lost on rewrite. What sandcast adds by itself.
- **Facts:** Notes: configuration section 1 (all).
- **Rules:** require `schema_version`, `base_image`, `allowed_domains_file`, `dotfiles`, `harnesses`, `mcp_servers|mcp`, `optional`; forbid `">=3\.12"`.

### Task 26: Components, fragments and recipes

- **Page:** `reference/components.adoc`. Voice reference. Skip the prose check.
- **Outline:** The component file: fields, installer kinds, check, image needs. Tiers and precedence. The 25 shipped components with installer, targets and profiles. Fragment file and allowed instructions. Recipe file and what promotion refuses. The registry client, hosting an own registry, and that none is published.
- **Facts:** Notes: configuration sections 3, 4 and 5; capture section 7 (promotion).
- **Rules:** require `installer`, `promoted_from`, `SANDCAST_COMPONENT_REGISTRY_URL`, `not published`, `emulation_unsafe`, `iproute2`.

### Task 27: Image contents

- **Page:** `reference/image.adoc`. Voice reference.
- **Outline:** Final user. Directories (`/opt/mise`, `/opt/sandcast`, `/etc/openshell/policy.yaml`, `/usr/share/sandcast/profiles`). Shell start and login command. Session environment and cleared variables. Policy. Labels. Table of differences between the `openshell` and `container` targets.
- **Facts:** Notes: core-build sections 3 and 6; openshell-profiles section 3 (label). Quote the policy and labels from the example run.
- **Rules:** require `/etc/openshell/policy\.yaml`, `io\.sandcast\.profiles-index`, `/opt/mise`, `SANDCAST_NO_SHELL_SWITCH`, `allowed-domains\.txt`.

### Task 28: Files, cache and variables

- **Page:** `reference/files.adoc`. Voice reference. Skip the prose check.
- **Outline:** The `.sandcast` directory with commit or not. Build outputs. Cache directory and its names. Configuration directory. Environment variables: read by sandcast, passed to mise, inherited by the engine, read inside the image.
- **Facts:** Notes: configuration sections 6.3 (isolation) and 8 (all).
- **Rules:** require `facts-v4`, `SANDCAST_CACHE_DIR`, `OPENSHELL_GATEWAY`, `\.sandcast/\.gitignore|\.gitignore`, `learnings\.yaml`. Narrow the global `facts/` rule only if it hits this page wrongly.

### Task 29: Status and known limits

- **Page:** `reference/status.adoc`. Voice reference. Persona both.
- **Outline:** Baseline versions from attributes. What was verified by a run and what against the source only (list of pages). Known problems with effect, workaround and issue link where one exists: mise lockfile format, push before verify, platform profile conflict, `--gateway` precedence, mistyped subcommands, registry not published, gateway tests on an older release, unpinned parts of a build, MCP credential cases, subscription login, issues 22, 23 and 24.
- **Facts:** Notes: the "Known limitations" parts of core-build section 5 and openshell-profiles section 7; the bug candidates in openshell-profiles section 4; sandcast:CHANGELOG.md:11-15,36-47. Task 2 report for observed differences.
- **Rules:** require `issues/22`, `issues/23`, `issues/24`, `issues/32`, `baseline-note`, `not published`.

### Task 30: Start here

- **Page:** `index.adoc`. Voice concepts. Follows `overview-contract.md`, start page shape. Written last, because it describes the finished guide.
- **Outline:** Opening from Problem and Outcome. One "Start here" line per persona. The four use cases, each with its capability and a link. What the parts are. How they fit (diagram `capture-to-sandbox`) and why together. Two ways to begin: capture, or without an agent. Status and limits in short, with a link to the status page. Where to go next, then the baseline note.
- **Facts:** The spec's Why card with its sources.
- **Rules:** require `why:problem@`, `why:outcome@`, `why:use-cases@`, `xref:developer/index\.adoc`, `xref:platform/index\.adoc`, `image::capture-to-sandbox\.svg`, `include::(ROOT:)?partial\$baseline-note\.adoc\[\]`.
