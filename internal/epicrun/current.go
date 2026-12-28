package epicrun

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/policy"
)

// Current evaluates the latest run strictly against its signed plan. In
// particular it never uses the ordinary approval's blocker exceptions.
func Current(q epicplan.Queryer, root, epic string) (*View, error) {
	r, err := Latest(q, epic)
	if err != nil || r == nil {
		return nil, err
	}
	v := &View{Run: *r, State: "paused"}
	v.Withdrawal, err = ReadWithdrawal(q, r.ID)
	if err != nil {
		return nil, err
	}
	if v.Withdrawal != nil {
		v.State = "withdrawn"
		return v, nil
	}
	if err := RequireEnabled(); err != nil {
		v.State, v.Changes = "disabled", []string{err.Error()}
		return v, nil
	}
	p, err := epicplan.Preview(q, epic)
	if err != nil {
		return nil, err
	}
	if p.State == "done" || p.State == "cancelled" {
		v.Changes = append(v.Changes, "epic is "+p.State)
	}
	if r.Plan.Snapshot == nil || r.Plan.Snapshot.Documents == nil {
		return nil, fmt.Errorf("pre-approval record has no full plan binding")
	}
	binding, changes := currentBinding(q, root, p, *r)
	v.Changes = append(v.Changes, changes...)
	v.Changes = append(v.Changes, epicplan.SnapshotChanges(*r.Plan.Snapshot, *binding.Snapshot)...)
	if r.Plan.Generation != binding.Generation && slices.Equal(r.Plan.Snapshot.Validations, binding.Snapshot.Validations) {
		v.Changes = append(v.Changes, "validation list changed")
	}
	cancelled := CancelledTasks(p)
	for _, id := range cancelled {
		if !slices.Contains(r.Cancelled, id) {
			v.Changes = append(v.Changes, id+" cancelled")
		}
	}
	for _, id := range r.Cancelled {
		if !slices.Contains(cancelled, id) {
			v.Changes = append(v.Changes, id+" no longer cancelled")
		}
	}
	if len(v.Changes) == 0 {
		v.State = "current"
	}
	return v, nil
}

// Compare ledger requirements even when the default branch or its documents
// are unavailable. Missing external evidence also pauses the run.
func currentBinding(q epicplan.Queryer, root string, p epicplan.Plan, r Record) (epicplan.Binding, []string) {
	var changes []string
	loaded, err := policy.Load(root)
	if err != nil {
		return p.Binding, []string{"default branch policy unavailable: " + err.Error()}
	}
	if loaded.Source.Commit == "" {
		return p.Binding, []string{"default branch policy unavailable"}
	}
	repo, repoErr := Repository(root)
	if repoErr != nil || repo.String() != r.Repository {
		changes = append(changes, "origin repository changed or unavailable")
	}
	if r.Base.Ref != loaded.Source.Ref {
		changes = append(changes, "default branch changed")
	}
	if !slices.Equal(r.ProtectedPaths, loaded.Effective.EpicProtectedPaths) {
		changes = append(changes, "protected paths changed")
	}
	binding, err := epicplan.RunBindingAt(q, r.EpicID, root, loaded.Source.Commit)
	if err != nil {
		return p.Binding, append(changes, "plan documents unavailable: "+err.Error())
	}
	return binding, changes
}

// RequireCurrent is the run currency gate for subsequent epic operations. Call
// it again with a fresh ledger snapshot immediately before sending a merge.
func RequireCurrent(q epicplan.Queryer, root, epic, runID string) (Record, error) {
	if err := RequireEnabled(); err != nil {
		return Record{}, err
	}
	v, err := Current(q, root, epic)
	if err != nil {
		return Record{}, err
	}
	if v == nil || v.Run.ID != runID {
		return Record{}, fmt.Errorf("epic run is missing or has changed")
	}
	if v.State != "current" {
		return Record{}, fmt.Errorf("epic run is %s: %s", v.State, strings.Join(v.Changes, "; "))
	}
	return v.Run, nil
}
