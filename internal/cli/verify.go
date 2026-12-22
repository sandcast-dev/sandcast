package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rhuss/sandcast/internal/build"
	"github.com/rhuss/sandcast/internal/fsutil"
	"github.com/rhuss/sandcast/internal/pipeline"
	"github.com/rhuss/sandcast/internal/plan"
	"github.com/rhuss/sandcast/internal/safetext"
	"github.com/rhuss/sandcast/internal/verify"
)

func (a *App) verifyCommand() *cobra.Command {
	var target, image string
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Run every component check inside the built image",
		Long: `verify runs each component's check as the image's final user under the
container engine (no gateway needed), writes verify.yaml, reports every
result, and exits 1 if any check failed.

For the OpenShell target it always adds session checks: every component
check runs again, after every binary of the component that resolves in the
image environment must resolve through the session PATH too, in a login
bash and an interactive bash started with the barest environment OpenShell
gives a session (only HOME, USER, TERM and the fallback PATH), and in a zsh
image (shell.program zsh, or a zsh component without a shell section) also in an interactive login zsh. The
startup check of the selected shell program (session.zsh.startup or
session.bash.startup) fails when the interactive shell does not read the
curated rc or writes to stderr.`,
		Args: args(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			env, err := a.pipelineEnv()
			if err != nil {
				return err
			}
			t, err := pipeline.TargetOf(env.Manifest, target)
			if err != nil {
				return pipelineErr(err)
			}
			dir := env.Layout.BuildDir(t)
			planPath := filepath.Join(dir, plan.PlanFile)
			if err := checkBuildDir(env.Layout, dir); err != nil {
				return err
			}
			if _, err := os.Stat(planPath); errors.Is(err, os.ErrNotExist) {
				return usageErr("no plan for the %s target; run \"sandcast build --target %s\" first", t, t)
			}
			// A build rewrites the plan, the image and verify.yaml; verify
			// reads and writes them only while no build runs.
			unlock, err := build.LockTarget(dir, t)
			if err != nil {
				return err
			}
			defer unlock()
			p, err := plan.Load(planPath)
			if err != nil {
				return err
			}
			if image == "" {
				image = env.Manifest.Target(t).Ref()
			}
			report, err := pipeline.Verify(cmd.Context(), env, dir, image, p.Platform.Value, &pipeline.Planned{Plan: p, Dir: dir})
			if report != nil {
				if a.opts.json {
					if jerr := writeJSON(a.Stdout, report); jerr != nil {
						return jerr
					}
				} else {
					printVerify(a, report)
				}
			}
			if errors.Is(err, verify.ErrChecksFailed) {
				return silentErr{code: ExitFailure}
			}
			return pipelineErr(err)
		},
	}
	cmd.Flags().StringVar(&target, "target", "", "openshell or container (default: openshell when the manifest declares it, else container)")
	cmd.Flags().StringVar(&image, "image", "", "image to verify (default: the target's image and tag)")
	return cmd
}

// checkBuildDir refuses a build directory reached through a symlink or
// holding a symlink among the entries sandcast writes there (exit 2), before
// a command locks it and writes into it.
func checkBuildDir(l fsutil.Layout, dir string) error {
	if err := l.CheckNoSymlinks(dir); err != nil {
		return withCode(ExitUsage, err)
	}
	if err := l.CheckNoSymlinkEntries(dir, fsutil.BuildEntries()...); err != nil {
		return withCode(ExitUsage, err)
	}
	return nil
}

func printVerify(a *App, r *verify.Report) {
	var image, session []verify.Result
	for _, res := range r.Results {
		if res.IsSession() {
			session = append(session, res)
		} else {
			image = append(image, res)
		}
	}
	tb := newTable(a.Stdout, "COMPONENT", "RESULT", "VERSION", "OUTPUT")
	for _, res := range image {
		tb.rowOutput(firstLine(res.Output), res.ComponentKey, verifyResult(res), orDash(res.Version))
	}
	_ = tb.flush()
	if len(session) > 0 {
		_, _ = fmt.Fprintln(a.Stdout, "\nsession checks (cleared environment as in an OpenShell session):")
		tb = newTable(a.Stdout, "CHECK", "CONDITION", "RESULT", "OUTPUT")
		var notes []string
		for _, res := range session {
			tb.rowOutput(firstLine(res.Output), res.ComponentKey, res.Condition, verifyResult(res))
			// A note repeats for each session condition; it is printed
			// once per component.
			component := res.ComponentKey
			if parts := strings.SplitN(component, ".", 3); len(parts) == 3 {
				component = parts[2]
			}
			for _, n := range res.Notes {
				if line := "note: " + component + ": " + n; !slices.Contains(notes, line) {
					notes = append(notes, line)
				}
			}
		}
		_ = tb.flush()
		for _, n := range notes {
			_, _ = fmt.Fprintln(a.Stdout, safetext.EscapeLines(n))
		}
	}
	_, _ = fmt.Fprintf(a.Stdout, "verify %s: %d passed, %d failed\n", r.Image.Reference, r.Passed, r.Failed)
}

func verifyResult(res verify.Result) string {
	if res.OK {
		return "ok"
	}
	return "FAIL (" + res.Status + ")"
}

// firstLine returns the first line of check output for a table cell, escaped
// and cut to 60 bytes.
func firstLine(s string) string {
	s, _, _ = strings.Cut(safetext.EscapeLines(s), "\n")
	if len(s) > 60 {
		s = strings.ToValidUTF8(s[:57], "") + "..."
	}
	return orDash(s)
}
