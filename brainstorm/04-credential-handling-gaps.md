# Brainstorm: Credential handling gaps

**Date:** 2026-12-23
**Status:** active

## Problem Framing

sandcast promises that credentials never enter the manifest, the plan, the fragments, the profiles, or the image.
Three findings show where a user can rely on this promise and be wrong.

1. The scan does not recognize some common forms of a password, so the value gets into the image without a message.
2. It recognizes a credential in a dotfile but replaces it silently, so the user finds a broken setting in the sandbox and no explanation.
3. The error message for a failed component registry shows the password that the user put into the registry URL, for example in the log of a CI job.

They affect everybody who takes over a shell configuration or dotfiles, and CI jobs with a private component registry.
The scan also looks into archives at `7da2eb1`, but the three findings are still open there.
The first finding continues the idea `deny-by-default-credentials` in the [idea inbox](idea-inbox.md): four review passes already showed that better heuristics alone do not converge.

## Proposals

### Gaps in the scan, a silent replacement, and a password in an error message

All three concern how sandcast finds and hides credential values.

#### The scan misses several forms: values under the names `PASS` and `db_pass`, values after a password option or after `curl -u`, values with spaces, numbers, and values that start with a path prefix. <!-- UF-8 -->

Kind: bug, re-verified at `a6b5a4d9837c`.

Where:

- `internal/redact/redact.go:47`

  > const MinKeyValueLength = 12

Evidence: Seen in trials with made-up values.

Proposed change: Decide on the deny-by-default rule first. Independent of that, add the listed key names and the password options of common commands to the scan, with a test for each form.

#### The error message of the component registry prints a password from the registry URL in clear text. <!-- UF-9 -->

Kind: bug, re-verified at `a6b5a4d9837c`.

Where:

- `internal/component/remote.go:261`

  > GET %s: %s

Evidence: Seen in a trial with a local server and a user name with a password in `SANDCAST_COMPONENT_REGISTRY_URL`.

Proposed change: Print the URL without its user information, for example with `url.URL.Redacted()`, in every error of the registry client.

#### A credential in a dotfile is replaced by a placeholder without a notice, and the setting stops working. <!-- UF-11 -->

Kind: bug, re-verified at `a6b5a4d9837c`.

Where:

- `internal/plan/relocation.go:223`

  > content, _ := redact.Replace(in.Content)

Evidence: The list of replacements is discarded. Seen in a run.

Proposed change: Pass the list of replacements on and print one notice for each dotfile, with the path, the line, and the kind of the credential.

## Key Requirements

- A credential that sandcast replaces is always reported, with the file and the line but without the value.
- No message, log, or report contains the user information of a URL.
- The documentation says which forms the scan does not find, so that nobody takes a clean scan as a proof.
- New rules cause no false positives in the shipped components, profiles, and the reference project.

## Open Questions

- Is a deny-by-default rule for MCP entries and secret flags the answer to the first finding, with the scan as a backstop, or should the listed forms be added to the scan first?
- Should a replaced credential in a dotfile only be a notice, or should the build stop until the user confirms it?
- Does sandcast want to support credentials in the registry URL at all, or should it refuse them and read them from a separate variable?

---

The findings above come from a source-verified documentation review and were re-verified at `a6b5a4d9837c4e6f1ade7a0a86c5f872bc168649`.
