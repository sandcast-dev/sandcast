# Brainstorm: Provider profiles from build to gateway

**Date:** 2026-12-23
**Status:** active

## Problem Framing

A build writes provider profiles, and `sandcast profiles import` copies them to the OpenShell gateway.
On this way, several things can go wrong for a user who does everything right:

1. A tool that is a script, for example a Python or Node.js program, gets a profile with the wrong path, so OpenShell denies its connections. Nothing in the build points to it.
2. If a platform administrator has imported the same profile for all workspaces, sandcast reports a conflict in the user's own workspace, and the suggested `--update` fails.
3. The help of the command names the wrong gateway and the wrong default workspace. On a shared gateway, an import into the wrong place changes the access of other people.

The findings come from reading the code of both projects.
None of them was reproduced on a gateway.
All of them are still open at `7da2eb1`.

## Proposals

### Provider profiles: import conflicts, script tools, and misleading help texts

They affect the way from the built profiles to a gateway, and whether a tool gets its access.

#### The help of `profiles import` says that `--gateway` decides, but `OPENSHELL_GATEWAY_ENDPOINT` wins over it. <!-- UF-3 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- `internal/cli/profiles.go:194`

  > is the one --gateway names, else whatever the openshell CLI selects from

Evidence: openshell:crates/openshell-cli/src/main.rs:98-120 prefers the endpoint over the name.

Proposed change: Correct the help text, and warn if `--gateway` and `OPENSHELL_GATEWAY_ENDPOINT` are both set.

#### The help of `profiles import --workspace` names a current workspace that OpenShell does not store. <!-- UF-4 -->

Kind: doc-drift, re-verified at `a6b5a4d9837c`.

Where:

- `internal/cli/profiles.go:247`

  > default: the CLI's current workspace

Evidence: openshell:crates/openshell-cli/src/main.rs:516-526 uses `OPENSHELL_WORKSPACE`, else `default`.

Proposed change: Write "default: `OPENSHELL_WORKSPACE`, else `default`".

#### A profile with the scope `platform` counts as a conflict in the workspace, and `--update` then fails. <!-- UF-5 -->

Kind: bug, re-verified at `a6b5a4d9837c`.

Where:

- `internal/pipeline/profiles.go:321`

  > have[e.ID] = true

Evidence: The comparison uses only the id; the scope that internal/gateway/openshell.go:65-70 parses is not used. Derived from the source, not reproduced on a gateway.

Proposed change: Compare the scope as well as the id. For a profile of the platform, name the two ways that work: `--suffix`, or a copy in the workspace.

#### For a tool that is a script, the build writes the path of the script into the profile, while OpenShell compares the interpreter, and the profile is not flagged. <!-- UF-10 -->

Kind: bug, re-verified at `a6b5a4d9837c`.

Where:

- `internal/build/resolve.go:48`

  > command -v "$b"

Evidence: openshell:docs/how-it-works/policies/network-rules.mdx:57-61. Derived from the source.

Proposed change: Read the first line of the resolved file. If it is a script, flag the profile and name the interpreter in the message.

## Key Requirements

- A profile contains the executable that OpenShell compares, also for a script, or the build flags the profile.
- The import distinguishes a profile of the workspace from one of the platform and tells the user what they can do in each case.
- Before it changes anything, the import shows which gateway and which workspace it uses.
- The help texts match the behavior of the `openshell` CLI at the pinned release.

## Open Questions

- For a script, should the profile contain the interpreter? Then every program that runs with the same interpreter gets the access too. Is a flag in the profile, with the decision left to the user, the safer default?
- If the platform already has a profile with the same id, should the import create a copy in the workspace, or skip the profile when the content is the same?
- Should `--gateway` win over `OPENSHELL_GATEWAY_ENDPOINT` in sandcast, by removing the variable from the environment of the CLI, or is a warning enough?
- Can these cases be tested with a real gateway? `make test-gateway` needs an image with a compute driver.

---

The findings above come from a source-verified documentation review and were re-verified at `a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649`.
