# Data Model: Idea-inbox hardening batch

Only new or changed data. Names are proposals for the implementation, the meaning is binding.

## Build log (`internal/build`)

| Field | Meaning |
|---|---|
| file | `build.log`, opened without following links, truncated directly after the lock |
| progress | optional second writer (`--verbose`) |
| phase | the current phase, set by the last marker |

Transitions: `scan context` -> `pass 1` -> `resolve` -> `pass 2` -> `scan outputs` -> `verify` (optional) -> `push` (optional) -> outcome. The outcome (`succeeded`, `failed in <phase>`, `interrupted in <phase>`) is written exactly once, from any phase.

## Line writer (`internal/redact`)

| Field | Meaning |
|---|---|
| pending | bytes of the current line, at most 1 MiB |
| held | lines of an open private key block, at most 1 MiB |
| err | the first write error of the target; later input is still consumed |

Rules: only complete, redacted lines are written. `Close` flushes. The same secret gets the same placeholder within one writer.

## Archive scan (`internal/archive`, `internal/build`)

| Type | Fields |
|---|---|
| Limits | 10,000 entries, 256 MiB expanded, 3 levels per outermost archive; 2 GiB expanded per scan |
| Entry | path inside the archive, nested archives joined with `!/` (`a.zip!/b.tar.gz!/c.txt`), content |
| Problem | path of the outermost archive, reason |
| Finding | file path, entry (optional), key path or line, kind, masked excerpt |

Reasons: `encrypted`, `damaged`, `over the limit of <limit>`, `unsupported format <name>`, `contains data outside its entries`, `contains version control metadata`.

## Default platform (`internal/pipeline`)

| Field | Values | Stored in the plan |
|---|---|---|
| value | `linux/amd64`, `linux/arm64` | yes |
| source | `flag`, `manifest`, `host` | yes, unchanged |
| origin | `engine host`, `sandcast binary`, only for source `host` | no, used in messages |

## Probe result (`internal/probe`), cache format 5

| Field | Change |
|---|---|
| `checks[].paths` | removed, `bins[0].paths` is the source (group 1, without a format change; the probe script stops printing it in group 5) |
| `checks[].bins[].dangling` | new: links on the `PATH` whose target is missing or no executable file, each with path and target |
| `checks[].bins[].session` | new: hits and such links in the default session directories that the image `PATH` lacks, each with path, target and `dangling` |
| `checks[].bins` | covers the installer list first, then the other `provides` names |
| `facts.resolves_links` | new: whether the image can resolve links |
| `facts.overmount_home`, `facts.resolved_home` | new, optional: the overmount home the facts were probed for, and the path it resolves to |
| `facts.env` | also records every variable of the search path table |

Cache entries: identity is image digest, platform and format, plus component key and check hash for checks. Lifetime is 30 days since the last write.

## Search path rule (`internal/probe`)

| Field | Meaning |
|---|---|
| name | variable name |
| separators | `:`, `;` or both |
| special | the entry with a special meaning: none, `...`, a trailing separator, or `;;` |

Cleaning: drop entries under the overmount home, empty entries and entries that do not start with `/`. Keep the special entry in its place. Without any entry left the variable is cleared.

## Delta entry and plan (`internal/plan`)

| Field | Change |
|---|---|
| `probe_delta[].status` | a linked binary makes the component `missing`, except a locked mise component, which stays `shadow` |
| `probe_delta[].ignored_paths` | also lists links into the home, as `<path> -> <target>` |
| `image.removed_links` | new, optional: absolute paths of links to remove, sorted, unique |
| `components[].provides` | new, optional: names of the `provides` list that `bins` lacks (OpenShell target), so that the check after the installation covers them for every component |
| `unresolved[].path_bins` | new, optional: names of an optional component (OpenShell target) that must not lead into the workspace after installation |
| `components[].path_bins` | new, optional: names to check after installation, primary first, only for covered components |
| `image.env` | always holds `UV_PYTHON_INSTALL_DIR` for the OpenShell target |
| `image.dirs` | holds `/opt/sandcast/uv/python`, owner `user`, when the default is used |
| `policy` | `/opt/sandcast/uv` read-write when the default is used |

A binary is **hidden** when all its hits lie in the overmount home (installer list only). It is **linked** when its first hit in one of the two `PATH` orders lies outside and resolves into the home. A **covered** component has a hidden or linked binary and is installed, shadowed or built from a stored fragment.
