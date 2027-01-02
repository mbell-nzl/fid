package epiclanding

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/policy"
)

// Requirements attests the policy and Git comparison when CI is observed.
// The separate review event cannot choose a different set of changed paths
// or requirements. Path bytes preserve names outside the glob grammar.
type Requirements struct {
	PolicySnapshot int      `json:"policy_snapshot"`
	PolicyDigest   string   `json:"policy_digest"`
	Paths          [][]byte `json:"paths"`
}

func latestPolicy(q epicplan.Queryer) (Requirements, string, policy.Effective, error) {
	var requirements Requirements
	var ref, raw string
	var effective policy.Effective
	err := q.QueryRow(`SELECT sequence,digest,source_ref,effective_json FROM policy_snapshots ORDER BY sequence DESC LIMIT 1`).Scan(&requirements.PolicySnapshot, &requirements.PolicyDigest, &ref, &raw)
	if err != nil {
		return requirements, ref, effective, fmt.Errorf("read whole-epic review policy: %w", err)
	}
	err = json.Unmarshal([]byte(raw), &effective)
	return requirements, ref, effective, err
}

func admitRequirements(q epicplan.Queryer, r Record) error {
	if r.Requirements == nil {
		return fmt.Errorf("landing CI receipt %s lacks review requirements from an earlier rehearsal build; use a fresh rehearsal ledger", r.ID)
	}
	want, ref, effective, err := latestPolicy(q)
	if err != nil {
		return err
	}
	got := r.Requirements
	if got.PolicySnapshot != want.PolicySnapshot || got.PolicyDigest != want.PolicyDigest || got.Paths == nil || !strings.HasPrefix(ref, "origin/") ||
		!slices.Equal(r.CI.RequiredChecks, effective.RequiredGitHubChecks) {
		return fmt.Errorf("landing CI review requirements differ from the recorded default policy")
	}
	paths := policy.PathsFromBytes(got.Paths)
	if _, err := policy.Required(effective, "assured", r.Binding.EpicID, paths); err != nil {
		return err
	}
	_, err = epicreview.RequiredProfiles(paths, effective)
	return err
}

// ReviewEvidence identifies the ledger prerequisites of a review at the
// instant it is written. The live writer additionally checks artifact bytes
// and compares the paths and policy to Git. Replay uses the policy and paths
// attested by the exact CI receipt.
func ReviewEvidence(q epicplan.Queryer, b epicrecord.LandingBinding) (epicreview.Prerequisites, []string, error) {
	e := epicreview.Prerequisites{Checks: map[string]string{}, Validations: map[string]string{}}
	_, _, effective, err := latestPolicy(q)
	if err != nil {
		return e, nil, err
	}
	records, err := ReadRecords(q, b.RunID)
	if err != nil {
		return e, nil, err
	}
	observed, ci := latestObservations(records, b, effective)
	if ci < 0 {
		return e, nil, fmt.Errorf("whole-epic reviews require current checks and CI")
	}
	e.CI = records[ci].ID
	paths := policy.PathsFromBytes(records[ci].Requirements.Paths)
	checks, err := policy.Required(effective, "assured", b.EpicID, paths)
	if err != nil {
		return e, nil, err
	}
	for _, name := range checks {
		i, ok := observed[name]
		if !ok || !records[i].Check.Result.Counts {
			return e, nil, fmt.Errorf("whole-epic reviews require current checks and CI (missing counting check %s)", name)
		}
		e.Checks[name] = records[i].ID
	}
	e.Validations, err = reviewValidationIDs(q, b, effective)
	if err != nil {
		return e, nil, err
	}
	profiles, err := epicreview.RequiredProfiles(paths, effective)
	return e, profiles, err
}

func reviewValidationIDs(q epicplan.Queryer, b epicrecord.LandingBinding, effective policy.Effective) (map[string]string, error) {
	ids := map[string]string{}
	views, err := epicplan.Views(q, b.EpicID)
	if err != nil {
		return ids, err
	}
	for _, v := range views {
		name, check := strings.CutPrefix(v.Verifier, "check:")
		if !check || v.AfterLanding != "" {
			continue
		}
		definition, ok := effective.Checks[name]
		p := v.Pass
		if !ok || p == nil || p.Landing == nil || *p.Landing != b || p.Generation != v.Generation || p.Outcome != "passed" ||
			p.Definition == nil || checkrecord.Digest(*p.Definition) != checkrecord.Digest(checkrecord.DefinitionFor(definition)) || p.Check == nil || !p.Check.Counts {
			return ids, fmt.Errorf("whole-epic reviews require current check validation %s", v.ID)
		}
		ids[v.ID] = p.ID
	}
	return ids, nil
}

// AdmitReviewEvidence runs for live journal append, replay and archive
// import. Recompute selection at the review event, so an older pass or a
// later receipt cannot retroactively qualify a review.
func AdmitReviewEvidence(q epicplan.Queryer, r epicreview.Record) error {
	if r.Landing == nil {
		return fmt.Errorf("whole-epic review requires the exact landing binding")
	}
	e := r.Evidence
	if e == nil || e.Checks == nil || e.Validations == nil {
		return fmt.Errorf("epic landing review %s lacks frozen evidence from an earlier rehearsal build; use a fresh rehearsal ledger", r.ID)
	}
	want, profiles, err := ReviewEvidence(q, *r.Landing)
	if err != nil {
		return err
	}
	if e.CI != want.CI || !maps.Equal(e.Checks, want.Checks) || !maps.Equal(e.Validations, want.Validations) {
		return fmt.Errorf("whole-epic review evidence differs from current check, CI or validation receipts")
	}
	return (epicreview.Page{RequiredProfiles: profiles}).CheckProfiles(r.Review)
}
