# Brainstorm: Small fixes from the guide

**Date:** 2026-12-23
**Status:** active

## Problem Framing

Writing the sandcast Guide meant comparing every statement with the code at one commit.
This document collects the small differences that this comparison found.
Each of them costs a user some time: a recipe that fails in a later build, a check that passes although the next command refuses the manifest, or a documented option that does not work.
None of them needs a design of its own, but together they are worth one round of work.

Findings that the open pull requests [#33](https://github.com/sandcast-dev/sandcast/pull/33) and [#35](https://github.com/sandcast-dev/sandcast/pull/35) already fix are not listed.

## Proposals

### Promoting a fragment can produce a recipe that does not work

All of them are in sandcast promote and appear only in a later build.

#### The promotion of a fragment loses `emulation_unsafe` and copies the text after `RUN` unchanged, so the JSON form and options such as `--mount` give a recipe that cannot run. <!-- UF-12 -->

Kind: bug, re-verified at `a6b5a4d9837c`.

Where:

- `internal/build/promote.go:69`

  > if e := o.Existing; e != nil {

Evidence: `RUN ["/bin/echo","hi"]` and `RUN --mount=...` were promoted with exit code 0 in trials; the copy is in lines 134-215.

Proposed change: Copy `emulation_unsafe` from the existing component. Refuse the JSON form and options of `RUN` with a message that says how to rewrite the line.

#### A fragment that contains only `WORKDIR` can be promoted, although the message says that a `RUN` step is required, and the recipe then no longer runs as root. <!-- UF-13 -->

Kind: bug, re-verified at `a6b5a4d9837c`.

Where:

- `internal/build/promote.go:202`

  > if len(steps) == 0 {

Evidence: Seen in a trial.

Proposed change: Count only `RUN` instructions for this check, and keep the user of the fragment for `WORKDIR`.

#### The help of `promote --name` promises the existing name, but the code uses the key. <!-- UF-14 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- `internal/cli/fragments.go:155`

  > default: the existing name or the key

Evidence: internal/build/promote.go:66-68.

Proposed change: Use the name of the existing component if there is one, as the help says.

### Commands accept or report too little: manifest validate, base image user, lock --json, skills check

In each case the user gets no hint, or a wrong one, at the point where the problem starts.

#### On the OpenShell target a numeric base image user without a passwd entry is replaced by `sandbox` without a notice. <!-- UF-6 -->

Kind: bug, re-verified at `a6b5a4d9837c`.

Where:

- `internal/plan/user.go:26`

  > u.Name == ""

Evidence: The comment at lines 42-43 says that such a user "stays numeric", which holds only for the container target. The effect depends on the engine: podman 6.2.1 adds a passwd entry for the user, so the name is not empty there and the user is kept. Derived from the source.

Proposed change: Print a notice when the final user is not the user of the base image, and correct the two comments.

#### `manifest validate` accepts manifests that `plan` or `build` refuses: short tokens, `env:NAME` and `file:PATH` in MCP entries, duplicate MCP names, several `env` entries for a URL server, and a URL that is not http(s). <!-- UF-7 -->

Kind: bug, re-verified at `a6b5a4d9837c`.

Where:

- `internal/pipeline/validate.go:24`

  > func ValidateReferences

Evidence: internal/pipeline/harness.go:34-47 and internal/profile/mcp.go run these checks only in `plan` and `build`. Seen in trials with `manifest validate`.

Proposed change: Run the checks of the harness adapter and of the MCP profiles in `ValidateReferences`, because they need no container engine.

#### `sandcast lock --json` prints plain text when there is nothing to lock. <!-- UF-15 -->

Kind: bug, re-verified at `a6b5a4d9837c`.

Where:

- `internal/cli/lock.go:64`

  > no mise tools in the manifest; nothing to lock

Evidence: The message goes to stdout before the JSON branch at line 85.

Proposed change: Print an empty report, with `locked` and `failed` as empty lists.

#### The hint of `skills check` does not name `--scope project` when the outdated copy is the one in the project. <!-- UF-18 -->

Kind: naming-ux, re-verified at `a6b5a4d9837c`.

Where:

- `internal/skills/check.go:63`

  > sandcast skills install --harness %s

Evidence: Following the hint updates another copy.

Proposed change: A naming or user-experience proposal for discussion: Name the scope of the outdated copy in the suggested command.

### Documentation does not match the code

Small corrections in the README, the guides, the reference, and the capture skill that fit into one change.

#### The README promises the same image, but the default base image has a moving tag and system packages are not locked. <!-- UF-19 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`README.md:15`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/README.md#L15)

  > rebuilds the same image from the same manifest and lockfile

Evidence: base-images.yaml:13-16 and internal/plan/fragments.go:28-54.

Proposed change: Say that the build uses the same versions of the tools in the lockfile, and name what can change.

#### The reference lists `components` as required; the code does not check it. <!-- UF-20 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`docs/configuration.md:53`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/docs/configuration.md#L53)

  > | `components` | list | yes |

Evidence: internal/manifest/manifest.go:301-410; a manifest without the field is valid.

Proposed change: Change the entry to optional.

#### The reference offers version ranges, which `sandcast lock` cannot lock for tools from mise. <!-- UF-21 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`docs/configuration.md:68`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/docs/configuration.md#L68)

  > `">=3.12"`

Evidence: The forms with `>=`, `^` and `~` failed in trials; docs/guides/build.md:66 recommends a range too.

Proposed change: Limit ranges to system packages and scripts, here and in `docs/guides/build.md`.

#### `sandcast plan` does not print the notes of a base image. <!-- UF-22 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`docs/configuration.md:180`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/docs/configuration.md#L180)

  > shown in the plan as base image notes

Evidence: internal/cli/plan.go:78-122; the notes are only in `plan.yaml`.

Proposed change: Print the notes in `sandcast plan`, or say that they are in `plan.yaml`.

#### The reference says that sandcast does not read `OPENSHELL_GATEWAY` and `OPENSHELL_GATEWAY_ENDPOINT`, but it does. <!-- UF-24 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`docs/configuration.md:429`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/docs/configuration.md#L429)

  > Not read by sandcast.

Evidence: internal/gateway/openshell.go:209,236.

Proposed change: Say that sandcast reads both variables to find the gateway for its warning about `localhost/` images.

#### The guide says that recent podman releases enable Rosetta by default, but they do not. <!-- UF-25 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`docs/guides/cross-arch.md:47`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/docs/guides/cross-arch.md#L47)

  > enable it by default for `applehv`

Evidence: The release notes of podman 5.6.0 and containers.conf(5) give the default `false`.

Proposed change: Tell the reader to set `rosetta = true`, without the statement about the default.

#### The recommended runner has a podman that is too old for sandcast. <!-- UF-26 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`docs/guides/cross-arch.md:101`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/docs/guides/cross-arch.md#L101)

  > use ubuntu-24.04-arm for arm64

Evidence: .github/workflows/ci.yml:42-43 says that sandcast needs podman 5; the runner has 4.9.3. The example at line 113 also pushes before the checks.

Proposed change: Recommend a runner with podman 5 or newer.

#### `CONTAINER_CONNECTION` has no effect on `sandcast lock`, which uses no container engine. <!-- UF-27 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`docs/guides/cross-arch.md:66`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/docs/guides/cross-arch.md#L66)

  > CONTAINER_CONNECTION=amd64-builder sandcast lock

Evidence: internal/cli/lock.go.

Proposed change: Remove the variable from the `sandcast lock` line.

#### The guide says that mise comes from its installer, but the build downloads the release binary from GitHub and checks its sha256. <!-- UF-28 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`docs/guides/build.md:243`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/docs/guides/build.md#L243)

  > comes from the `mise.run` installer

Evidence: internal/plan/fragments.go:74-81.

Proposed change: Describe the download from GitHub and the checksum.

#### The guide says that providers are attached at the start, but they can also be attached to and detached from an existing sandbox. <!-- UF-29 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`docs/guides/profiles.md:3`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/docs/guides/profiles.md#L3)

  > attached to it at start

Evidence: openshell:docs/how-it-works/providers/profiles.mdx:1344-1358.

Proposed change: Say that a provider can be attached when the sandbox is created or later.

#### The capture skill says that the shell configuration is installed under `/etc`, but it is under `/opt/sandcast`. <!-- UF-30 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`skills/capture/SKILL.md:134`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/skills/capture/SKILL.md#L134)

  > installed under `/etc`

Evidence: internal/plan/plan.go:28-42.

Proposed change: Name `/opt/sandcast`.

#### The skill contradicts itself: step 1 always passes `--platform` for a remote gateway. <!-- UF-31 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`skills/capture/SKILL.md:353`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/skills/capture/SKILL.md#L353)

  > only when the user builds for a platform other than

Evidence: skills/capture/SKILL.md:93-97.

Proposed change: Use one rule in both steps. The text in line 353 changes with pull request #33, but step 1 stays as it is.

#### A pattern without a slash matches at any depth of the search, not only in the project root. <!-- UF-32 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- [`components/README.md:37`](https://github.com/sandcast-dev/sandcast/blob/a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649/components/README.md#L37)

  > glob patterns relative to the project root

Evidence: internal/capture/match.go:231-240.

Proposed change: Describe the search depth and the difference between patterns with and without a slash.

## Key Requirements

- `sandcast promote` writes only recipes that can run, and refuses a fragment that it cannot convert before it changes a file.
- A manifest that passes `manifest validate` is not refused later for a reason that was visible in the manifest.
- With `--json`, a command always prints JSON.
- Every corrected statement in the documentation matches the code, and the guide in `docs/guide` stays in agreement with it.

## Open Questions

- Which checks of `plan` can `manifest validate` run without a container engine?
- Should `promote` convert the JSON form of `RUN` and drop options such as `--mount`, or refuse both?
- The guide has a reference of its own now. Do `docs/cli.md`, `docs/configuration.md`, and `docs/guides/` stay next to it, or should they become links to the guide?
- One pull request for the documentation and one for the code, or one per group?

---

The findings above come from a source-verified documentation review and were re-verified at `a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649`.
