// Package epiclanding reads and validates exact-commit landing evidence.
package epiclanding

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/policy"
)

// Target returns nil only when the epic has no open pre-approved run.
// A paused or disabled run cannot fall back to ordinary validation evidence.
func Target(q epicplan.Queryer, root, epic string) (*epicrecord.LandingBinding, error) {
	open, err := epicrun.Open(q)
	if err != nil || open == nil || open.EpicID != epic {
		return nil, err
	}
	run, err := epicrun.RequireCurrent(q, root, epic, open.ID)
	if err != nil {
		return nil, err
	}
	b, err := Binding(q, root, run)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func Binding(q epicplan.Queryer, root string, run epicrun.Permission) (epicrecord.LandingBinding, error) {
	main, err := policy.DefaultSource(root)
	if err != nil {
		return epicrecord.LandingBinding{}, err
	}
	epic, err := policy.ComparisonSource(root, run.Target())
	if err != nil {
		return epicrecord.LandingBinding{}, err
	}
	tree, err := policy.MergeTree(root, main.Commit, epic.Commit)
	if err != nil {
		return epicrecord.LandingBinding{}, fmt.Errorf("bring main into the epic before collecting landing evidence: %w", err)
	}
	b := epicrecord.LandingBinding{EpicID: run.EpicID, RunID: run.ID, ApprovalID: run.ApprovalID, Head: epic.Commit, Base: main.Commit, Tree: tree}
	_, err = epicmerge.AdmitLanding(q, b)
	return b, err
}
