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
	v.Reapprovals, err = ReadReapprovals(q, r.ID)
	if err != nil {
		return nil, err
	}
	if len(v.Reapprovals) != 0 && (r.Plan.Snapshot == nil || r.Plan.Snapshot.Documents == nil) {
		return nil, fmt.Errorf("original pre-approval record has no full plan binding")
	}
	approved := Approved(*r, v.Reapprovals)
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
	if approved.Plan.Snapshot == nil || approved.Plan.Snapshot.Documents == nil {
		return nil, fmt.Errorf("pre-approval record has no full plan binding")
	}
	binding, changes, identityErr := currentBinding(q, root, p, approved.Record)
	v.IdentityError = identityErr
	v.Changes = append(v.Changes, changes...)
	v.Changes = append(v.Changes, PlanChanges(approved, binding, CancelledTasks(p), approved.ProtectedPaths)...)
	stop, err := RecordedStop(q, approved)
	if err != nil {
		return nil, err
	}
	if stop == nil {
		stop, err = LivePathStop(q, root, approved)
		if err != nil {
			return nil, err
		}
	}
	v.Stop = stop
	if stop != nil {
		v.Changes = append(v.Changes, stop.Summary)
	}
	if len(v.Changes) == 0 {
		v.State = "current"
	}
	return v, nil
}

// Compare ledger requirements even when the default branch or its documents
// are unavailable. Missing external evidence also pauses the run. The error
// is the re-approval refusal for a changed repository or default branch.
func currentBinding(q epicplan.Queryer, root string, p epicplan.Plan, r Record) (epicplan.Binding, []string, error) {
	loaded, err := policy.Load(root)
	if err != nil {
		return p.Binding, []string{"default branch policy unavailable: " + err.Error()}, nil
	}
	if loaded.Source.Commit == "" {
		return p.Binding, []string{"default branch policy unavailable"}, nil
	}
	repo, repoErr := Repository(root)
	repository := repo.String()
	if repoErr != nil {
		repository = ""
	}
	changes, identityErr := CheckIdentity(r, repository, loaded.Source.Ref)
	if !slices.Equal(r.ProtectedPaths, loaded.Effective.EpicProtectedPaths) {
		changes = append(changes, "protected paths changed")
	}
	binding, err := epicplan.RunBindingAt(q, r.EpicID, root, loaded.Source.Commit)
	if err != nil {
		return p.Binding, append(changes, "plan documents unavailable: "+err.Error()), identityErr
	}
	return binding, changes, identityErr
}

// UnavailableError is an expected refusal of permission for a run. Errors
// reading the run or its plan retain their original type.
type UnavailableError struct {
	Message string
}

func (e *UnavailableError) Error() string { return e.Message }

// RequireCurrent is the run currency gate for subsequent epic operations. Call
// it again with a fresh ledger snapshot immediately before sending a merge.
func RequireCurrent(q epicplan.Queryer, root, epic, runID string) (Permission, error) {
	if err := RequireEnabled(); err != nil {
		return Permission{}, &UnavailableError{Message: err.Error()}
	}
	v, err := Current(q, root, epic)
	if err != nil {
		return Permission{}, err
	}
	if v == nil || v.Run.ID != runID {
		return Permission{}, &UnavailableError{Message: "epic run is missing or has changed"}
	}
	if v.State != "current" {
		return Permission{}, &UnavailableError{Message: fmt.Sprintf("epic run is %s: %s", v.State, strings.Join(v.Changes, "; "))}
	}
	return Approved(v.Run, v.Reapprovals), nil
}
