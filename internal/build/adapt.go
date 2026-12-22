package build

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rhuss/sandcast/internal/plan"
	"github.com/rhuss/sandcast/internal/profile"
	"github.com/rhuss/sandcast/internal/safetext"
	"github.com/rhuss/sandcast/internal/verify"
)

// adaptProfiles resolves the binary paths in the stage image, checks that
// none of them leads into the mounted workspace (checkPaths), writes the
// profile set adapted to them, runs AfterResolve and scans what pass 2 adds
// to the image. It returns the value of the profiles index label.
func (r *run) adaptProfiles(ctx context.Context) (string, error) {
	r.Log.Phase(PhaseResolve, r.stage)
	p := r.Plan
	resolutions, hits, err := Resolve(ctx, r.Engine, r.stage, p.Platform.Value, p)
	if err != nil {
		return "", err
	}
	r.res.Resolutions = resolutions
	notices, err := checkPaths(p, hits)
	r.res.Notices = append(r.res.Notices, notices...)
	if err != nil {
		return "", err
	}
	stageID, err := r.Engine.ImageID(ctx, r.stage)
	if err != nil {
		return "", err
	}
	set, err := r.adaptedSet(resolutions, stageID)
	if err != nil {
		return "", err
	}
	profilesDir := filepath.Join(r.Dir, ProfilesDirName)
	if err := os.RemoveAll(profilesDir); err != nil {
		return "", err
	}
	if err := set.WriteDir(profilesDir); err != nil {
		return "", err
	}
	r.res.Profiles = set
	for _, ip := range set.Index.Profiles {
		if ip.Flagged {
			r.res.Flagged = append(r.res.Flagged, ip)
		}
	}
	if r.AfterResolve != nil {
		if err := r.AfterResolve(set); err != nil {
			return "", err
		}
	}
	// The adapted profiles and the AfterResolve outputs go into the image in
	// pass 2; check them first. build.log is checked after the build.
	// verify.yaml never enters the image and is checked when written.
	if err := r.scan(ctx, LockFileName, BuildLogName, verify.FileName); err != nil {
		return "", err
	}
	return set.LabelJSON()
}

// adaptedSet adapts the profiles of the plan to the resolved binaries and
// flags those with binaries that the sandbox can replace.
func (r *run) adaptedSet(resolutions []Resolution, stageID string) (*profile.AdaptedSet, error) {
	profiles, binaries, err := withMCPProfiles(r.Plan, r.Profiles, resolutions)
	if err != nil {
		return nil, err
	}
	writable, err := WritableBinaries(r.Plan, binaries)
	if err != nil {
		return nil, err
	}
	set, err := profile.Adapt(profiles, binaries, profile.AdaptOptions{
		ImageLabel: profile.ImageLabel(r.ManifestName),
		Image: profile.ImageRef{
			Name: r.Image, Tag: tagOrLatest(r.Tag), Digest: normalizeID(stageID), Platform: r.Plan.Platform.Value,
		},
	})
	if err != nil {
		return nil, err
	}
	flagWritable(set, writable)
	return set, nil
}

// writableReason starts the flag reason of a profile with binaries that the
// sandbox can replace.
const writableReason = "binaries under paths the sandbox can write (policy read_write or owned by the final user), so any process placed there gets this profile's network access: "

// flagWritable flags every profile of set with entries in writable (see
// WritableBinaries). A profile already flagged keeps its reason.
func flagWritable(set *profile.AdaptedSet, writable map[string][]string) {
	reasons := map[string]string{}
	for i := range set.Profiles {
		ap := &set.Profiles[i]
		if w := writable[ap.UpstreamID]; len(w) > 0 && !ap.Flagged {
			ap.Flagged, ap.FlagReason = true, safetext.Escape(writableReason+strings.Join(w, ", "))
			reasons[ap.UpstreamID] = ap.FlagReason
		}
	}
	for i := range set.Index.Profiles {
		ip := &set.Index.Profiles[i]
		if r, ok := reasons[ip.UpstreamID]; ok {
			ip.Flagged, ip.FlagReason = true, r
		}
	}
}

// withMCPProfiles adds a generated profile for every harness MCP server
// whose endpoint no referenced profile covers, bound to the agent's resolved
// binaries (FR-039).
func withMCPProfiles(p *plan.Plan, all profile.Set, res []Resolution) (profile.Set, map[string][]string, error) {
	binaries := ProfileBinaries(p, res)
	if len(p.Harnesses) == 0 {
		return all, binaries, nil
	}
	out := profile.Set{}
	for id, e := range all {
		out[id] = e
	}
	for _, h := range p.Harnesses {
		// Only profiles bound to the agent cover its MCP endpoints: a host
		// that another component's profile lists (api.github.com for gh) is
		// still denied to the agent's binary.
		referenced := profile.Set{}
		if c := p.Component(h.Component); c != nil {
			for _, id := range c.Profiles {
				if e, ok := all[id]; ok {
					referenced[id] = e
				}
			}
		}
		var agent []string
		for _, r := range res {
			if r.Component == h.Component && r.Path != "" {
				agent = append(agent, r.Path)
			}
		}
		generated, _, err := profile.MCPProfiles(h.MCPServers, referenced, agent)
		if err != nil {
			return nil, nil, fmt.Errorf("harness %s: %w", h.Name, err)
		}
		for _, g := range generated {
			out[g.ID] = profile.Entry{Profile: g, Tier: profile.TierProject, SourceFile: "generated from harness " + h.Name + " mcp_servers"}
			binaries[g.ID] = append([]string{}, g.Binaries...)
		}
	}
	return out, binaries, nil
}

// normalizeID turns an image ID into sha256:<hex>.
func normalizeID(id string) string {
	id = strings.TrimSpace(id)
	if strings.HasPrefix(id, "sha256:") {
		return id
	}
	return "sha256:" + id
}
