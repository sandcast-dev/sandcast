# Lockfile Format Seed Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `sandcast lock` writes a version 3 lockfile for a new project with every host mise from 2026.9.16 up.

**Architecture:** `Lock` seeds its temporary workspace with a lockfile that contains only the format version when the project has none, and mise keeps that format. A separate CI workflow runs the integration suite with the newest mise release.

**Tech Stack:** Go, testify, GitHub Actions, mise, podman.

**Spec:** `docs/superpowers/specs/2026-12-22-lockfile-format-seed-design.md`

## Global Constraints

- `LockFormatVersion` stays 3, `MisePin` stays v2026.10.4, `MiseMinHost` stays 2026.9.16. No upper limit for the host mise.
- Tests and documentation ship in the same branch as the fix (constitution, principle I).
- Build and test through make targets. Never run `go build` directly.
- No em-dashes or en-dashes, and no contractions in documentation.
- No AI attribution in commit messages.
- The working tree holds unrelated changes in `brainstorm/` and `review-findings*.md`. Stage files by name, never with `git add -A`.

## Review Focus

- mise exits 0 without touching the seed: the error says "mise lock wrote no lockfile", and no file appears in the project (Task 1).
- mise rewrites the lockfile without any tool entry: `Lock` fails and no file appears (Task 1).
- A future mise ignores the seed and writes a newer format: the error names both versions, and no file appears (Task 1).
- The project holds a version 5 lockfile written by hand with a current mise: the error says to delete it and run `sandcast lock` again, which now works (Task 1).
- A project with a version 3 lockfile: mise still sees that file byte for byte (existing `TestLockSeedsExistingLockfile`).

---

### Task 1: Seed the lock workspace

**Files:**
- Modify: `internal/mise/lockcmd.go` (`Lock` and its doc comment)
- Test: `internal/mise/lockcmd_test.go`
- Modify: `docs/pins.md` (section "mise"), `CHANGELOG.md` (Unreleased)

**Interfaces:**
- Consumes: `LockFormatVersion` in `internal/mise/lock.go`; `newFake`, `writeLock`, `goTool`, `goArm64` in the test file.
- Produces: unexported `var lockSeed []byte` in `internal/mise/lockcmd.go`. The signature of `Lock` does not change.

- [ ] **Step 1: Create the branch and commit the design and the plan**

```bash
git switch -c fix/32-lockfile-format-seed
git add docs/superpowers/specs/2026-12-22-lockfile-format-seed-design.md docs/superpowers/plans/2026-12-22-lockfile-format-seed.md
git commit -m "docs: design and plan for the lockfile format seed (#32)"
```

- [ ] **Step 2: Write the failing tests**

In `TestLockSuccess`, which runs without a lockfile, replace `assert.Equal(t, "", call.seeded)` with:

```go
assert.Equal(t, "lockfile_version = 3\n", call.seeded)
```

Add the same assertion on `fake.lockCalls[0].seeded` to `TestLockBump`. Add this row to `TestLockRejectsBadInput`, with `newerLock` written next to `badLock` and containing `"lockfile_version = 5\n"`:

```go
{name: "newer lockfile", tools: []Tool{goTool}, platforms: bothPl, lockPath: newerLock, wantErr: "delete it and run sandcast lock again"},
```

Add a new test:

```go
func TestLockNewProjectWithoutUsableOutput(t *testing.T) {
	tests := []struct {
		name    string
		output  string // mise.lock written by mise, "" leaves the seed untouched
		wantErr string
	}{
		{name: "seed untouched", wantErr: "mise lock wrote no lockfile"},
		{name: "no tool entry", output: lockHeader, wantErr: "mise.lock has no entry for go"},
		{name: "newer format", output: "lockfile_version = 6\n", wantErr: "unsupported mise lockfile format version 6: sandcast reads version 3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lockPath := filepath.Join(t.TempDir(), "mise.lock")
			fake := newFake(func(dir string, _ []string) (string, error) {
				if tt.output == "" {
					return "", nil
				}
				return "", os.WriteFile(filepath.Join(dir, "mise.lock"), []byte(tt.output), 0o600)
			})
			_, err := Lock(context.Background(), fake, []Tool{goTool}, []string{"linux-arm64"}, lockPath)
			require.ErrorContains(t, err, tt.wantErr)
			assert.NoFileExists(t, lockPath)
		})
	}
}
```

- [ ] **Step 3: Run the tests and see the seed assertions fail**

Run: `go test ./internal/mise/ -run 'TestLock' -count=1`
Expected: FAIL in `TestLockSuccess` and `TestLockBump`, because `seeded` is `""`. The other new cases pass already: they pin behavior that must survive the change.

- [ ] **Step 4: Implement the seed in `Lock`**

Declare `lockSeed` from `LockFormatVersion` as `"lockfile_version = <n>\n"`, with a comment that says why it exists: since v2026.11.15 mise writes new lockfiles in format 5, but keeps the format of an existing one. When `existing` is nil, write `lockSeed` to `wsLock`. After the mise runs, treat workspace content equal to `lockSeed` as no lockfile by setting `data` to nil, only when `existing` is nil. Leave `existing` nil for a new project, because the later error and merge logic depends on it. Update the doc comment of `Lock`.

- [ ] **Step 5: Run the checks**

Run: `make verify`
Expected: tests and lint pass.

- [ ] **Step 6: Run the integration tests that failed, with the current host mise**

Run: `mise --version`, which must report 2026.11.15 or newer, then `make build`, then:

```bash
go test -tags integration -count=1 -timeout 30m -run 'TestCoreFlow|TestSessionEnvironment|TestProjectMiseFilesIgnored|TestCaptureManifestBuilds|TestLockfileDecidesVersions' ./tests/integration/...
```

Expected: PASS for all five.

- [ ] **Step 7: Update the documentation**

`docs/pins.md`, section "mise": after the paragraph on the two uses of mise, explain that `sandcast lock` starts a new lockfile from a version 3 seed because mise since v2026.11.15 writes new lockfiles in version 5, which the pinned mise cannot read. In step 2, add that the seed follows `LockFormatVersion`.

`CHANGELOG.md`, under Unreleased: a new section `### New projects with a current host mise ([#32](https://github.com/sandcast-dev/sandcast/issues/32))` with one bullet that names the symptom, the affected releases (2026.11.15 and newer) and the fix, and says that existing lockfiles are not affected.

- [ ] **Step 8: Commit**

```bash
git add internal/mise/lockcmd.go internal/mise/lockcmd_test.go docs/pins.md CHANGELOG.md
git commit -m "fix(lock): keep lockfile format 3 for new projects (#32)"
```

### Task 2: Run the integration suite with the newest mise

**Files:**
- Create: `.github/workflows/mise-latest.yml`
- Modify: `docs/pins.md` (section "mise")

**Interfaces:**
- Consumes: `make test-integration`; the podman and mise install steps of the `integration` job in `.github/workflows/ci.yml`.
- Produces: nothing for later tasks.

- [ ] **Step 1: Write the workflow**

Name `mise-latest`, `permissions: contents: read`, and one job `integration` on `ubuntu-26.04` with these triggers:

```yaml
on:
  schedule:
    - cron: "17 5 * * 1"
  workflow_dispatch:
  pull_request:
    paths:
      - "internal/mise/**"
      - "internal/version/**"
      - ".github/workflows/mise-latest.yml"
```

The steps are those of the `integration` job in `ci.yml`, including the SHASUMS256.txt check, with one difference: the version comes from the newest release instead of `MisePin`, in a step with `GH_TOKEN: ${{ github.token }}`:

```bash
version=$(gh release view -R jdx/mise --json tagName --jq .tagName)
```

A comment at the top says why the workflow is separate: a new mise release must not break unrelated pull requests.

- [ ] **Step 2: Check the workflow locally**

Run: `yq '.on, .jobs.integration.steps[].name' .github/workflows/mise-latest.yml` and `gh release view -R jdx/mise --json tagName --jq .tagName`
Expected: the triggers and step names, and a tag such as `v2026.12.15`.

- [ ] **Step 3: Document it**

`docs/pins.md`, step 5 ("Check the host side"): the oldest supported release is still checked by hand; the `mise-latest` workflow checks the newest one weekly and on pull requests that touch the mise code or the pins.

- [ ] **Step 4: Commit**

```bash
git add .github/workflows/mise-latest.yml docs/pins.md
git commit -m "ci: run the integration suite with the newest mise (#32)"
```

The workflow first runs on the pull request, because its own path is in the filter. That run must pass before the merge.
