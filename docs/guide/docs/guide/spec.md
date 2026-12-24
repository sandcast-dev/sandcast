# sandcast Guide: specification

Status: approved by the author on 2026-12-23. Baseline: sandcast a6b5a4d (main), OpenShell v0.1.13, mise v2026.10.4.

## Why

Slots marked `(author)` have no source that states them. The author approved their text on 2026-12-23, and changed Problem, Outcome, and the first use case on 2026-12-24.

**Problem.** (author) OpenShell runs AI agents in sandboxes and limits what they can reach. It starts each sandbox from a container image, but it does not say how to create an image that fits your work. The default image has neither the tools of your project nor your shell setup, nor the MCP servers, plugins, and skills of your coding agent. When you add a tool yourself, the sandbox still blocks its network access until somebody writes a matching rule for it.

**Outcome.** (author) Your local development environment is available in the sandbox. You have an image with your project's tools, your shell setup, and the parts of your Claude Code setup that you chose, together with the provider profiles that fit exactly this image. The description of the image is a handful of files in your repository, so you and your CI can build it again without an agent.

**Use cases.** (author, situations only)
1. Your agent knows your MCP servers, plugins, and skills on your machine, but not in the sandbox. The capture lists what Claude Code uses on the host, and you choose what goes into the image (`sandcast:skills/capture/SKILL.md:37-73`).
2. You start an agent on a Go project and the sandbox image has no Go toolchain. The capture proposes components from your project files and host tools, and the build installs what the base image does not have in the right version (`sandcast:internal/capture/match.go:93-194`, `sandcast:internal/plan/delta.go:142-164`).
3. Your team wants every member and the CI job to use the same tool versions in the sandbox. The manifest and the lockfile are committed, and the build installs the locked versions with checksums (`sandcast:internal/fsutil/layout.go:11-23`, `sandcast:internal/plan/fragments.go:111-136`).
4. You run an OpenShell gateway for several projects and need network rules that match the paths inside each image. The build rewrites the binary paths of every provider profile, and `sandcast profiles import` sends the result to the gateway (`sandcast:internal/profile/adapt.go:93-113`, `sandcast:internal/pipeline/profiles.go:264-361`).
5. You need a tool that sandcast does not know. You describe it in a component file or store an install fragment, and a working fragment can become a recipe (`sandcast:internal/plan/plan.go:305-374`, `sandcast:internal/build/promote.go:38-118`).

**Components.**
- sandcast turns a project directory into a sandbox image that contains the project's tools, and writes the provider profiles for that image (`sandcast:README.md:3-5`).
- OpenShell is an open-source runtime that executes autonomous AI agents in isolated sandboxes and lets them reach only the files, credentials and network destinations that a policy allows (`openshell:docs/about/overview.mdx:11`).
- mise installs development tools and selects their versions for each project. Its lockfile records the exact versions (`mise:docs/dev-tools/index.md:7`, `mise:docs/dev-tools/mise-lock.md:8-11`).
- Claude Code is the coding agent that runs the two sandcast skills in this release (`sandcast:README.md:11`). No pinned source of its own, see decided question 2.
- podman is the container engine that builds the image. docker is the fallback (`sandcast:internal/engine/detect.go:36-65`). No pinned source of its own, see decided question 2.

**Fit.** The capture skill runs in Claude Code and writes the manifest. The sandcast binary reads the manifest, uses mise to lock tool versions, and uses podman to inspect the base image and build the new one (`sandcast:README.md:9-15`). The `openshell` CLI imports the generated profiles into a gateway, and the gateway starts sandboxes from the image (`sandcast:internal/gateway/openshell.go:239-282`, `openshell:docs/how-it-works/gateways/overview.mdx:11-19`).

**Why this combination.** The obvious alternative is a hand-written Containerfile plus hand-written OpenShell profiles. sandcast compares the base image with your manifest and lockfile, and installs only what is missing or present in another version than the locked one (`sandcast:internal/plan/delta.go:142-164`). It also resolves the real path of each tool in the finished image (`sandcast:internal/build/resolve.go:41-72`), which matters because OpenShell matches network rules against the resolved executable, not a symlink (`openshell:docs/how-it-works/policies/network-rules.mdx:64-70`).

**Status and limits.** sandcast 0.1.0 is its first release, published as a pre-release (`sandcast:CHANGELOG.md:36-38`). Claude Code is the only supported agent for the skills (`sandcast:CHANGELOG.md:40`). The gateway tests of sandcast last ran against OpenShell v0.1.3 (`sandcast:CHANGELOG.md:13-15`). The remote component registry is not published (`sandcast:CHANGELOG.md:44`).

## Purpose

After reading the guide, a developer can get from a project directory to a running OpenShell sandbox with their own tools and shell, and can fix the build when it fails. A platform engineer can prepare the gateway, the base images, the profiles and the CI job that a team needs for this.

The guide follows the code at the baseline. Where the existing files in `docs/` disagree with the code, the guide states what the code does.

## Approaches

| Approach | Trade-off | Decision |
|---|---|---|
| A. One example project from start to finish, then task pages (26 pages) | Most work, but each page answers one question and can be linked from an error message | Chosen |
| B. The same scope on about 15 merged pages | Fewer runs, long pages that are hard to link to | Not chosen |
| C. One page per command | Easy to verify, but repeats `docs/cli.md` and does not explain why a step matters | Not chosen |

Decided by the author: the quick start assumes an existing OpenShell gateway. The guide does not describe installing a local gateway, because the v0.1.13 gateway image and Homebrew formula contain no podman or docker driver.

## Goals, non-goals and failure conditions

Goals:
- The developer path works from top to bottom for a reader who has never seen sandcast or OpenShell.
- Current problems appear on the page where the reader meets them, with the workaround.
- The reference is complete: every command, flag, manifest field, exit code and variable at the baseline.

Non-goals:
- Contributing to sandcast, refreshing its pins, its golden files and tests.
- Installing an OpenShell gateway or its drivers. The guide links to the OpenShell documentation.
- Filing the sandcast problems found during the research. The status page links issues that exist and describes the others without a link. `/guide:upstream` files them later, after the author's approval.
- Open pull requests 33 and 34. `/guide:evolve` picks them up after the merge.
- Changing or removing the existing files in `docs/`, or fixing sandcast.

The guide fails if a reader follows a page and the described result does not happen, or if it promises behavior that was never run without saying so. Different version numbers, digests and timings are expected, and the pages say so.

## Conventions

- **Example project.** All developer pages use one small Go project, `greeter`, with a single module dependency, so that the module proxy profile has a purpose. Its manifest contains `go`, `starship` and `fzf`, the `claude-code` harness, zsh as the shell and the `openshell` target. The base image is the shipped default, `nvidia-community-base`. Tool versions in the manifest are exact. The base image keeps its moving tag, and the page about updates shows how to pin its digest.
- **Image name.** The example uses a registry reference, `quay.io/<user>/greeter`, because it works with every gateway. The page that starts the sandbox pushes the image first and says when `localhost/greeter` without a push is enough.
- **sandcast binary.** Readers and the CI job build sandcast from source at the baseline commit, because the v0.1.0 binaries carry the OpenShell v0.1.3 pin. The install page names the binaries and this difference.
- **Real output.** The first task of the plan builds the pinned sandcast binary and runs these steps with podman: `init`, `components match`, `manifest validate`, `lock`, `lock --bump`, `plan` and `build --verify` for `greeter`, one component file, one fragment with its promotion, one `container` target build, and a few failures that are cheap to provoke. Nothing is pushed. The output stays in the git-ignored run directory. Pages quote only this output or messages from the code. The run uses its own home directory, so it does not touch the author's `~/.claude`, and it removes its images afterwards.
- **What is not run.** Everything that needs a gateway (`profiles import`, `provider create`, `sandbox create`), the interactive capture, builds for another architecture, and the CI workflow. The capture tutorial describes the questions and the answers for `greeter` and shows no invented transcript. Each affected page (8, 15, 17, 18, 19, 20) carries one short note that its steps are verified against the source and not by a run, and the status page lists them.
- **Teams.** The guide recommends one OpenShell workspace per project. Developers import at workspace scope with the default ids. Projects that share a workspace use `--suffix`.
- **Host mise.** The guide tells the reader to use a mise release that writes lockfile format 3, names the pinned mise release as a known good one, and explains the workaround for newer releases.
- **Terms.** "Workspace" means the OpenShell gateway workspace. The directory mounted at `/sandbox` is called "the sandbox directory".

## Persona journeys

**Developer.** Start page, install, capture (or the page without an agent), start a sandbox. Later: shell and dotfiles, Claude Code and secrets, unknown tools, updating tools, failed builds.

**Platform engineer.** Start page, how sandcast works, network access, platform overview, gateway and image delivery, base images, profiles, CI, other architectures, network denials.

## Pages

26 pages. Paths are relative to `content/modules/ROOT/pages/`.

### Overview (voice: concepts)

1. `index.adoc`, Start here. The introduction, following the start page shape of the overview contract: the reader's situation, one entry line per persona, the use cases, what the parts are, how they fit (diagram `capture-to-sandbox`), status and limits.
2. `how-it-works.adoc`, How sandcast works. Capture and build as two halves, the manifest and the lockfile, the probe of the base image, the plan, the two passes, verify. What is reproducible and what is not: the default base image is a moving tag, and system packages, home dotfiles and plugins are not pinned.
3. `network-access.adoc`, OpenShell and network access. Gateway, sandbox, provider, provider profile, policy and workspace in plain words. How the policy in the image and the attached providers form the effective policy (diagram `network-access`). Importing grants nothing until a provider is attached. Child processes of an allowed program have its access.

### Developer guide (voice: technical)

4. `developer/index.adoc`, Overview. What the developer achieves and the order of the pages.
5. `developer/install.adoc`, Install sandcast. Requirements, building from source, the release binaries and their older OpenShell pin, podman 5, the mise version, installing and checking the skills.
6. `developer/capture.adoc`, Capture your first project. Tutorial with `greeter`: each question of `/sandcast-capture` in order, what to answer, what is written when, how to correct the result, then lock, plan and build.
7. `developer/without-agent.adoc`, Build without an agent. `init`, `components match`, editing the manifest, `manifest validate`, `lock`, `plan`, `build --verify`, with real output. How to read the plan table. `build` plans again and does not take over flags from an earlier `plan`. A last section builds a plain container image from the same manifest and runs it with podman.
8. `developer/run-sandbox.adoc`, Start a sandbox. From the built image and an existing gateway to an agent that works on the project: push the image, import the profiles, create one provider per profile, create the sandbox with `--from` and `--provider`, a smoke test. The image contains the tools and not the project, so the page uploads the project with `sandbox upload`, opens a shell with `sandbox exec`, and brings results back with `sandbox download`. `--upload` at creation cannot be combined with a trailing command (`openshell:crates/openshell-cli/src/main.rs:1564-1573`). The command that `build` prints attaches no provider.
9. `developer/shell-and-dotfiles.adoc`, Bring your shell and dotfiles. What the skill removes and rewrites, `shell.components`, which dotfiles are accepted and where they land, single files only, what happens on another machine.
10. `developer/claude-code.adoc`, Claude Code and secrets. MCP servers, plugins and skills in the image, what is not carried over, placeholders and how their values arrive, which credential shapes are refused and which short values are missed.
11. `developer/unknown-tools.adoc`, Add a tool sandcast does not know. Choosing between a component file, a fragment and `/sandcast-build`. One worked component, one worked fragment, repair, learnings, promotion, what to commit.
12. `developer/update-tools.adoc`, Update tools and rebuild. `lock --bump`, changing a version, all platforms in one `lock` command, pinning the base image digest, caches, importing changed profiles again.
13. `developer/fix-builds.adoc`, Fix a failed build. By symptom: lock, plan, pass 1, credential scan, verify. Real messages, `build.log`, the debug image.

### Platform guide (voice: technical)

14. `platform/index.adoc`, Overview. What the platform engineer provides to the developers and in which order.
15. `platform/gateway.adoc`, Prepare the gateway and deliver images. CLI and gateway versions, roles for workspace and platform scope, one workspace per project, how the CLI selects gateway and workspace (including the precedence of `OPENSHELL_GATEWAY_ENDPOINT`), registry push versus shared engine storage, when the `localhost/` warning stays silent.
16. `platform/base-images.adoc`, Provide a base image. Shipped entries, what an image must offer, the user registry file and its merge rules, why a committed manifest should contain the full reference, `overmount_home`.
17. `platform/profiles.adoc`, Manage provider profiles. Tiers, adaptation and flagged profiles, writing and linting a project profile, import with `--dry-run`, `--update` and `--suffix`, scopes, the conflict with platform profiles of the same id, removing profiles.
18. `platform/ci.adoc`, Build in CI. What must be committed, a complete GitHub Actions workflow, verify before push, what the job does not need, what differs from a laptop build.
19. `platform/other-architectures.adoc`, Build for another architecture. How the platform is chosen, the emulation notice, Rosetta, a remote podman host.
20. `platform/network-denials.adoc`, Fix import errors and network denials. Import and provider messages, denied connections, reading the logs without hiding the denials, the effective policy, what overrides the policy of the image.

### Reference (voice: reference)

21. `reference/commands.adoc`, Commands. Every command with flags, defaults, exit codes and JSON output, plus notes for scripts (a mistyped subcommand exits 0).
22. `reference/manifest.adoc`, Manifest. Every field with type, default and rules, and which command checks it.
23. `reference/components.adoc`, Components, fragments and recipes. The file formats, tiers and precedence, the shipped components with their profiles, the registry client and the fact that no registry is published.
24. `reference/image.adoc`, Image contents. User, directories, shell start, session environment, policy, labels, and the differences between the `openshell` and `container` targets including `allowed-domains.txt`.
25. `reference/files.adoc`, Files, cache and variables. The `.sandcast` directory, what to commit, build outputs, cache, configuration directory, environment variables.
26. `reference/status.adoc`, Status and known limits. Versions, what was verified by a run and what was not, known problems with workarounds and links to their issues.

## Diagrams

| Name | Shows | Used on |
|---|---|---|
| `capture-to-sandbox` | Project and host, capture skill, manifest and lockfile, sandcast binary with podman and mise, image and adapted profiles, gateway, sandbox | `index.adoc`, `how-it-works.adoc` |
| `network-access` | Policy in the image plus the rules of attached providers form the effective policy. A request from a tool is matched by destination and by executable | `network-access.adoc` |

Both are drawn with the Excalidraw server and exported as SVG.

## Captured visuals

None. sandcast has no web UI, its commands need a container engine of their own, and the pages show the output of the example run as text.

## Experimental content

None. Pull requests 33 and 34 are out of scope.

## Internal part

None.

## Left to the page authors

The wording, the order of the sections within a page, the exact source of `greeter` (within the convention above), and which messages from the research notes are frequent enough for the two troubleshooting pages.

## Decided questions

The author accepted the proposals below on 2026-12-23. Question 7 stays open until the publishing step.

1. **Problem, Outcome and the use-case situations** are approved as written.
2. **Claude Code and podman** have no pinned source. Proposal: keep the one-sentence descriptions above, which cite what sandcast uses them for, and link to the documentation of both products.
3. **Diagrams** are drawn in this run. The Excalidraw server is available.
4. **Credentials for MCP servers.** The code generates a profile for MCP servers with a URL, but not for servers started by a command, and it does not declare a variable that is used inside a URL. Proposal: the guide documents the header case only and lists the others as open on the status page.
5. **Claude subscription login.** A profile `claude-code-subscription` ships, but no component refers to it. Proposal: the guide says that API keys are the documented way and that the subscription profile must be referenced from a project component.
6. **Generic dotfiles** land in `/etc/xdg`. Whether each tool reads that directory depends on the tool. Proposal: the guide says so and tells the reader to check inside the image.
7. **GitHub Pages address.** `sandcast-dev.github.io/sandcast/` collides with the images of the website, which are served from `/sandcast/`. To be decided before the publishing workflow is installed, not before the pages are written.
