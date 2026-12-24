# sandcast Guide style guide

Project terms and rules that every page follows, on top of the built-in style rules (or the cc-prose voice profiles when cc-prose is installed). Page implementers and reviewers read this file. Keep one rule per bullet.

## Terms

- "sandcast" is always lowercase, also at the start of a sentence.
- "Capture" means the guided `/sandcast-capture` skill run that writes the manifest. It is a domain term; prose-check hits for this sense are false positives.
- "Manifest" means `.sandcast/manifest.yaml`. For a Kubernetes manifest, say so explicitly.
- "Component" means a sandcast component definition (a tool or package sandcast can check and install), not a software component in general.
- "Fragment" means an install fragment under `.sandcast/fragments/`; "recipe" means a fragment promoted to `.sandcast/recipes/`.
- "Profile" means an OpenShell provider profile. Say "shell configuration" for zsh or bash files.
- "Probe" means the inspection of a base image in a throwaway container.
- Product names are spelled exactly: sandcast, OpenShell, mise, podman, Claude Code.
- "Workspace" means the OpenShell gateway workspace. The directory mounted at `/sandbox` is "the sandbox directory".
- Persona names: "Developer" and "Platform engineer".

## Rules

- No em dash or en dash characters.
- Plain professional prose without contractions ("does not", never "doesn't"), as the repository's CLAUDE.md requires.
- AsciiDoc pages: one sentence per line.
- Versions and commits come from the baseline attributes, never typed.
- Task pages: a short paragraph on why, then numbered steps, then a `Check:` line with the expected result.
- The guide has its own command and configuration reference. Verify it against the code, not against `docs/cli.md` or `docs/configuration.md`.

## Diagram colors

- Besides the palette of the global constraints, a white box with a gray (`#495057`) border is a server outside OpenShell, for example `proxy.golang.org`.
- Gray stands for sandcast in `capture-to-sandbox` and for OpenShell in `network-access`; each legend says which.
