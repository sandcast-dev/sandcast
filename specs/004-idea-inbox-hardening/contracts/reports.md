# Contract: notices, reports and messages

## Build report

No new fields. Changed meaning:

| Field | Change |
|---|---|
| `pushed` | `false` as well when verify failed or could not run |
| `verify` | present before any push |
| `notices` | plan notices, runtime notices, then the notices of the build itself |

## New notices of the build

| Kind | Form |
|---|---|
| `unscanned-archive` | `unscanned-archive: <path in the build directory>: <reason>; its content was not checked completely for credentials` |
| `yaml-as-text` | `yaml-as-text: <path in the build directory>: <which YAML>; scanned as text only, which does not find a secret on the line after its key` |
| `slow-scan` | `slow-scan: <path in the build directory>: its scan for credentials takes longer than 10s`; on stderr only |
| `build-log` | `build-log: push: the output could not be written: <error>` |
| `build-log` | `build-log: push: the log was removed, because a credential in the push output could not be replaced: <error>`; the report then names no build log |
| `workspace-path` | `workspace-path: <component>: <binary> is not on the PATH after the installation` for a binary other than the primary one |

`unscanned-archive` and `yaml-as-text` are printed on stderr before pass 1 as well. A credential in a path is replaced by a placeholder. None of these enters `plan.yaml`.

## New or changed plan notices

| Kind | When |
|---|---|
| `workspace-path` for `image` | `UV_PYTHON_INSTALL_DIR` of the base image is replaced by the sandcast directory, with the old value |
| `workspace-path` for `image` | the image cannot resolve links, so links into the overmount home were not checked |
| `reprovisioned`, `hidden` | also for linked binaries, with `<path> -> <target>` |

The notice that a linked binary "still comes first on PATH, so the mounted workspace provides it" disappears.

## Messages

| Situation | Exit | Text contains |
|---|---|---|
| Default platform from the binary | - | `the container engine did not report its architecture (<reason>); using linux/<arch> of the sandcast binary` |
| Lockfile has no entry for the default platform | 2 | the platform, `from the engine host` or `from the sandcast binary`, and `sandcast lock --platform <platform>` |
| Engine host with an unsupported architecture | 2 | the platform and `engine host` |
| Credential in an archive | 1 | `<archive>!/<entry>`, line or key path, kind, masked excerpt |
| Binary resolves into the overmount home after installation | 1 | component, binary, path and target |
| Primary binary without a hit after installation | 1 | component and binary |
| uv directory of a component or harness in the overmount home | 2 or 1, as other guard errors today | the variable, the value and the overmount home |
| Push failed | 1 | `push <image>:` and up to five redacted lines, none when the log has lost lines |
| Tag names another image than the one built, or its ID is not known, before the push | 1 | `push <image>:` and `nothing was pushed, build again` |
| Harness file that is a named pipe, a socket or a device | 1 | the file and `is not a regular file` |
| Binary path from the image with control characters | 1 | component, binary and the quoted path |
| Push section cannot be redacted and the log cannot be removed | 1 | the file name |

## Escaping

In notices, unresolved reasons and findings every control character appears as `\xNN` or `\uNNNN`. The printed log tail and the check output keep tabs and line ends.

## Skills

Bundle version 0.3.0. `sandcast skills check` reports older installed skills as outdated, as for every version change.
