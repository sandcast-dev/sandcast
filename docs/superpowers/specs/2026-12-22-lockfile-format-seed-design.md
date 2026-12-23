# Lock new projects with a recent host mise

Issue: [#32](https://github.com/sandcast-dev/sandcast/issues/32). Status: approved on 2026-12-22.

## Intent

`sandcast lock` must work for a project without a lockfile with every host mise from `MiseMinHost` (2026.9.16) up, as the README, `docs/cli.md` and `docs/pins.md` promise. Since v2026.11.15, mise writes new lockfiles in format version 5. sandcast and the mise pinned for images (v2026.10.4) read only version 3, so a new project cannot be locked, planned or built.

## Goals

- A new project gets a version 3 lockfile, whatever the host mise release.
- A later format change in mise is noticed by CI, without breaking unrelated pull requests.

## Non-goals

- Reading or writing lockfile version 5, or moving `MisePin`.
- An upper limit for the host mise version.
- Support for `npm:` tools. `sandcast lock` rejects them with the pinned mise as well, because their lock entries have no platform tables, and it discards the extra files mise writes for them under `.mise/locks`. This is a separate issue.

## Approaches

1. **Seed the workspace with a version 3 lockfile (chosen).** mise keeps the format of an existing lockfile until `mise lock --upgrade` runs. This is a small change in one function, and every supported host release keeps working.
2. **Move to version 5.** This needs a newer `MisePin` and a parser for the new format, and shuts out host releases that cannot write version 5.
3. **Refuse a host mise of 2026.11.15 or newer.** This gives a clear error, but blocks users with a current mise.

## Evidence

Checked by hand on 2026-12-22 with 11 tools (claude, codex, gh, go, jq, node, npm:prettier, python, rust, starship, uv) for linux-arm64 and linux-x64:

| Host mise | Seed | Format written |
|-----------|------|----------------|
| 2026.12.6 | no | 5 |
| 2026.12.6 | yes | 3 |
| 2026.12.15, `--bump` | yes | 3 |
| 2026.9.16 | yes | 3 |
| 2026.10.4 | no | 3 |

mise v2026.10.4 in a linux-arm64 container installed 10 of the 11 tools from the lockfile written by 2026.12.15. `npm:prettier` failed because of the missing `.mise/locks` files, which v2026.10.4 writes as well.

## Design

**`Lock` in `internal/mise/lockcmd.go`.** When there is no lockfile at `lockPath`, write a `mise.lock` into the temporary workspace that contains only `lockfile_version = 3`, derived from `LockFormatVersion`. An existing lockfile is copied as before.

After the mise runs, a workspace lockfile that is still identical to the seed counts as no lockfile. The reported reason stays "mise lock wrote no lockfile", and the seed never reaches the project. The seed is not an existing lockfile: when no tool can be locked, `Lock` still returns an error and writes nothing.

**Unit tests in `internal/mise/lockcmd_test.go`.** Without a lockfile, mise finds the seed, with and without `--bump`. With a lockfile, mise finds that file unchanged. When mise leaves the seed untouched, `Lock` fails with "mise lock wrote no lockfile" and creates no file.

**CI.** A new workflow, separate from `ci.yml`, runs `make test-integration` with the newest mise release. It runs weekly, on manual dispatch, and on pull requests that touch `internal/mise/**`, `internal/version/**` or the workflow itself. The download is checked against the release's `SHASUMS256.txt`, as in `ci.yml`. The existing job keeps the pinned mise. The integration tests that fail today without a lockfile cover the bug, so no new integration test is needed.

**Documentation.** `docs/pins.md` explains the seed and the workflow, and says that a new `LockFormatVersion` changes the seed too. `CHANGELOG.md` gets an entry for the fix. The host requirement in the README and `docs/cli.md` is correct again and stays as it is.

## Left to the builder

Names of the constant or helper, the workflow file name, and the weekly time slot.
