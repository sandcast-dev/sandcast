---
runbook_version: 1
feature: 004-idea-inbox-hardening
status: drafted
mode: light
steps_total: 7
step_results: pending,pending,pending,pending,pending,pending,pending
drafted_at: e209e5f
drafted_fingerprint: 427fc26a985d7fce6f6105aef4ed1748fc1fe0c5c0ad827ee4e43315852fd622
tested_at:
tested_fingerprint:
updated: 2026-12-22
---

# Try it: Idea-inbox hardening batch

<!-- runbook-status -->
> **Status:** drafted · 0 of 7 steps · Mode: light · Drafted at e209e5f · 2026-12-22
<!-- /runbook-status -->

## What you're testing

One small project goes from an empty directory to a built image. It uses the container target and `ubuntu:24.04`, so it needs neither mise nor an OpenShell gateway and downloads little.

1. The default platform comes from the container engine.
2. The build log names every phase and the outcome.
3. A credential inside a zip file stops the build, and an archive that cannot be checked is named.
4. An image that fails its checks is not pushed.

The steps do not cover workspace isolation (issues #22 to #24), because the rule is off for the container target. `TestWorkspaceLinksDoNotRun` checks it, see [Not covered here](#not-covered-here).

All commands run from the root of the sandcast checkout. The project and the sandcast cache live in `/tmp/sc-try`.

## Test environment

No fixtures. Needed on the machine: podman 5 or newer with a running machine, `jq` and `python3`.

## Steps

### Step 1 of 7: Build the binary (US6)

**Why this step:** Every later step uses the binary of this branch.

**Run:**

```
make build && ./sandcast version
```

**What you should see:** The version ends in the commit of this branch, `openshell` is `v0.1.13`, and the skill bundle is `0.3.0`.

**If you see something else:** Skill bundle 0.2.1 means the binary comes from another checkout.

**Result:**

### Step 2 of 7: Create a project (US4)

**Why this step:** The manifest names no platform, so sandcast has to choose one.

**Needs:** Step 1

**Run:**

```
mkdir -p /tmp/sc-try/project && ./sandcast init --project /tmp/sc-try/project --name sc-try --target container --base-image ubuntu-24.04 --image localhost/sc-try && cat /tmp/sc-try/project/.sandcast/manifest.yaml
```

**What you should see:** A manifest with the target `container`, the image `localhost/sc-try` and no `platform` line.

**If you see something else:** "already exists" means that an earlier try is still there. Run step 7 first.

**Result:**

### Step 3 of 7: The platform follows the engine (US4)

**Why this step:** The plan has to use the architecture of the machine podman runs on, not that of the binary.

**Needs:** Step 2

**Run:**

```
podman info --format '{{.Host.Arch}}' && SANDCAST_CACHE_DIR=/tmp/sc-try/cache ./sandcast plan --project /tmp/sc-try/project --json | jq -c .platform
```

**What you should see:** The first line is an architecture such as `arm64`. The plan shows `linux/` with the same architecture and the source `host`. On stderr, lines announce the planning and the probe.

**If you see something else:** A message that the engine did not report its architecture means that podman did not answer, and the architecture of the binary was used.

**Result:**

### Step 4 of 7: Follow a build in its log (US1)

**Why this step:** The log has to tell at any time what the build is doing.

**Needs:** Step 2

**Run:**

```
SANDCAST_CACHE_DIR=/tmp/sc-try/cache ./sandcast build --verify --project /tmp/sc-try/project && grep '^### sandcast' /tmp/sc-try/project/.sandcast/build/container/build.log
```

**What you should see:** Markers in this order: `scan context`, `pass 1`, `resolve`, `pass 2`, `scan outputs`, `verify` and `done: succeeded`.

**If you see something else:** A last line `done: failed in ...` names the phase to look at in the log.

**Result:**

### Step 5 of 7: Archives in the build context (US2)

**Why this step:** A credential in an archive has to stop the build before anything is built, and an archive nobody can check has to be named.

**Needs:** Step 4

**Run:**

```
python3 -c "import zipfile; zipfile.ZipFile('/tmp/sc-try/project/.sandcast/build/container/notes.zip', 'w').writestr('deploy/token.txt', 'gh' + 'p_' + 'a1B2c3D4e5F6' * 3)" && printf '\3757zXZ\0' > /tmp/sc-try/project/.sandcast/build/container/data.tar.xz; SANDCAST_CACHE_DIR=/tmp/sc-try/cache ./sandcast build --project /tmp/sc-try/project; grep '^### sandcast' /tmp/sc-try/project/.sandcast/build/container/build.log; rm /tmp/sc-try/project/.sandcast/build/container/notes.zip /tmp/sc-try/project/.sandcast/build/container/data.tar.xz
```

**What you should see:** An `unscanned-archive` notice for `data.tar.xz`, then an error that names `notes.zip!/deploy/token.txt` with a masked value. The log has only `scan context` and `done: failed in scan context`.

**If you see something else:** A finished build means that the archive was not scanned.

**Result:**

### Step 6 of 7: No push after a failed check (US1)

**Why this step:** An image that fails its checks must not reach a registry. The fragment installs nothing, so its check fails. The target is a port on this computer where no registry listens.

**Needs:** Step 2

**Run:**

```
mkdir -p /tmp/sc-try/broken && ./sandcast init --project /tmp/sc-try/broken --name sc-broken --target container --base-image ubuntu-24.04 --image localhost:9/sc-broken && python3 -c "import pathlib; p = pathlib.Path('/tmp/sc-try/broken/.sandcast/manifest.yaml'); p.write_text(p.read_text().replace('components: []', 'components:\n  - key: notthere'))" && printf 'RUN true\n' | ./sandcast fragments write notthere --project /tmp/sc-try/broken; SANDCAST_CACHE_DIR=/tmp/sc-try/cache ./sandcast build --verify --push --json --project /tmp/sc-try/broken | jq -c '{pushed, failed: [.verify.results[] | select(.ok | not) | .component_key]}'; grep '^### sandcast' /tmp/sc-try/broken/.sandcast/build/container/build.log
```

**What you should see:** `pushed` is `false` and `notthere` is in the list of failed checks. The log ends with `verify` and `done: failed in verify`, without a `push` marker.

**If you see something else:** A `push` marker or a connection error means that the push ran before the checks.

**Result:**

### Step 7 of 7: Clean up (US3)

**Why this step:** The images and the project are only for this try.

**Run:**

```
podman rmi localhost/sc-try:latest localhost:9/sc-broken:latest; rm -rf /tmp/sc-try
```

**What you should see:** podman lists the removed images, and `/tmp/sc-try` is gone.

**If you see something else:** "image not known" for one of them means that its step did not run.

**Result:**

## Not covered here

- **Workspace isolation (US5):** it needs a base image with planted links and a workspace mounted over it. `TestWorkspaceLinksDoNotRun` in `tests/integration/workspace_test.go` does that with a control. It needs a mise that writes lockfile version 3, such as 2026.10.4. Run it with `make build && go test -tags integration -count=1 -timeout 30m -run TestWorkspaceLinksDoNotRun ./tests/integration/...`.
- **A killed sandcast on Linux (US3):** `go test ./internal/proc` on Linux kills a parent process and checks its child. On macOS there is no such protection, as the build guide says.
- **A push with a credential in its output (US1):** covered by unit tests, because it would need a registry that prints one.

## Coverage

| Story | Covered |
|---|---|
| US1 log, push and verify | steps 4 and 6 |
| US2 archives | step 5 |
| US3 nothing left behind | only by tests, see above |
| US4 platform, control characters | steps 2 and 3; control characters only by tests |
| US5 workspace isolation | only by tests, see above |
| US6 structure | step 1 uses the result; the rest is internal |

## Results
