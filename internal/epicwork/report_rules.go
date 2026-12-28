package epicwork

import (
	"slices"
	"strconv"
	"strings"

	"github.com/mbell-nzl/fid/internal/pathglob"
	"github.com/mbell-nzl/fid/internal/policy"
)

func (r *reportReader) readRules(t taskReport) error {
	h := t.handoff
	if h == nil || h.ChangedPaths == nil {
		r.add(reportRules, t.ID, "changed paths missing (%s) · %s · %s", t.handoffDescription(), t.State, t.Title)
		return nil
	}
	r.add(reportRules, t.ID, "%s · %s · %s", t.handoffDescription(), t.State, t.Title)
	if t.State == "in_progress" {
		r.add(reportRules, t.ID, "updated hand-off missing (showing last recorded paths)")
	}
	if t.frozen == nil {
		r.add(reportRules, t.ID, "hand-off policy missing")
	}
	if r.current == nil && t.frozen == nil {
		r.add(reportRules, t.ID, "Assured path classification missing")
		return nil
	}
	count := 0
	for _, path := range h.Paths() {
		current, err := assuredPath(r.current, path)
		if err != nil {
			return err
		}
		historical, err := assuredPath(t.frozen, path)
		if err != nil {
			return err
		}
		if !current && !historical {
			continue
		}
		count++
		mark := "Assured"
		if !current {
			mark += " under hand-off policy"
		}
		names, err := definesChecks(path, r.current, t.frozen)
		if err != nil {
			return err
		}
		if path == ".fid.toml" {
			mark += " · check policy"
		}
		if strings.HasPrefix(path, ".github/workflows/") {
			mark += " · CI definition"
		}
		if len(names) != 0 {
			mark += " · check definition: " + strings.Join(names, ", ")
		}
		if !pathglob.ValidPath(path) {
			mark += " · check definition not known (unsupported path)"
		}
		quoted := strconv.Quote(path)
		r.add(reportRules, t.ID, "%s · %s", quoted, mark).Literals = []string{quoted}
	}
	if count == 0 {
		r.add(reportRules, t.ID, "No Assured paths identified in recorded hand-off")
	}
	return nil
}

func assuredPath(p *policy.Effective, path string) (bool, error) {
	if p == nil {
		return false, nil
	}
	floor, err := policy.ComputeFloor(*p, []string{path})
	return floor.Raise("") == "assured", err
}

func definesChecks(path string, policies ...*policy.Effective) ([]string, error) {
	var names []string
	for _, p := range policies {
		if p == nil {
			continue
		}
		for name, check := range p.Checks {
			for _, pattern := range check.DefinedBy {
				glob, err := pathglob.Compile(pattern)
				if err != nil {
					return nil, err
				}
				if glob.Match(path) {
					names = append(names, name)
					break
				}
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}
