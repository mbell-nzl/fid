// Package epicrun defines the recorded pre-approval and the live permission
// boundary. Journal admission can validate the records in every build.
package epicrun

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/pathglob"
	"github.com/mbell-nzl/fid/internal/policy"
)

// RecordVersion identifies rehearsal records with run-wide stop semantics,
// including the atomic return on a task's first judge HOLD.
const RecordVersion = 3

type Record struct {
	Version            int                  `json:"version"`
	ID                 string               `json:"id"`
	EpicID             string               `json:"epic_id"`
	Branch             string               `json:"branch"`
	Base               policy.Source        `json:"base"`
	Repository         string               `json:"repository"`
	Plan               epicplan.Binding     `json:"plan"`
	Cancelled          []string             `json:"cancelled"`
	ProtectedPaths     []string             `json:"protected_paths"`
	CI                 []github.WorkflowRun `json:"ci"`
	InstallIndependent bool                 `json:"install_independent"`
	Actor              string               `json:"actor"`
	Reason             string               `json:"reason"`
	At                 string               `json:"at"`
}

type Withdrawal struct {
	RunID  string `json:"run_id"`
	EpicID string `json:"epic_id"`
	Actor  string `json:"actor"`
	Reason string `json:"reason"`
	At     string `json:"at"`
}

type View struct {
	Run           Record       `json:"run"`
	State         string       `json:"state"`
	Changes       []string     `json:"changes,omitempty"`
	Withdrawal    *Withdrawal  `json:"withdrawal,omitempty"`
	Reapprovals   []Reapproval `json:"reapprovals,omitempty"`
	Stop          *Stop        `json:"stop,omitempty"`
	IdentityError error        `json:"-"`
}

func RequireEnabled() error {
	if !enabled {
		return fmt.Errorf("epic pre-approval is disabled in this build")
	}
	return nil
}

// ProtectedPaths validates the patterns and ensures that the policy file is
// itself protected. The final activation task supplies the complete list.
func ProtectedPaths(paths []string) error {
	self := false
	for _, pattern := range paths {
		glob, err := pathglob.Compile(pattern)
		if err != nil {
			return err
		}
		self = self || glob.Match(".fid.toml")
	}
	if !self {
		return fmt.Errorf("epic.protected_paths must protect .fid.toml itself")
	}
	return nil
}

func ValidatePlan(p epicplan.Plan) error {
	if p.State == "done" || p.State == "cancelled" {
		return fmt.Errorf("pre-approval requires an open epic")
	}
	if p.Binding.Snapshot == nil || p.Binding.Snapshot.Scheduling != "sequential" {
		return fmt.Errorf("pre-approval requires a sequential epic")
	}
	if !slices.ContainsFunc(p.Validations, func(v epicplan.Validation) bool { return v.AfterLanding == "" }) {
		return fmt.Errorf("pre-approval requires at least one validation due before landing")
	}
	return nil
}

// RequireFreshRun prevents an approval from treating a withdrawn run's
// branch and merged tasks as fresh work. An attempt still awaiting GitHub
// must also be reconciled before a fresh run can start.
func RequireFreshRun(q epicplan.Queryer, epic string) error {
	attempt, err := epicrecord.UnreconciledMergeAttempt(q, "", epic, "")
	if err != nil {
		return err
	}
	if attempt != "" {
		return fmt.Errorf("reconcile prior epic merge attempt %s before starting a new run", attempt)
	}
	return nil
}

func CancelledTasks(p epicplan.Plan) []string {
	ids := []string{}
	for _, task := range p.Tasks {
		if task.State == "cancelled" {
			ids = append(ids, task.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

// Admit validates a historical pre-approval against the ledger at that point.
// The test-only build gate belongs to runtime permission and writing, not
// replay: a normal build can read and withdraw a restored, versioned run.
func Admit(q epicplan.Queryer, r Record) error {
	if err := r.validateVersion(); err != nil {
		return err
	}
	if r.ID == "" || !r.InstallIndependent || !policy.Allows(r.Actor, policy.PersonDecisions) || strings.TrimSpace(r.Reason) == "" {
		return fmt.Errorf("invalid epic pre-approval identity or confirmation")
	}
	if err := ValidateBranch(r.EpicID, r.Branch, r.Base.Ref); err != nil {
		return err
	}
	if err := ProtectedPaths(r.ProtectedPaths); err != nil {
		return err
	}
	repo, err := github.ParseOrigin("https://github.com/" + r.Repository)
	if err != nil || repo.String() != r.Repository {
		return fmt.Errorf("invalid pre-approval repository")
	}
	if err := github.ValidateGreenCI(repo, strings.TrimPrefix(r.Base.Ref, "origin/"), r.Base.Commit, r.CI); err != nil {
		return err
	}
	open, err := Open(q)
	if err != nil {
		return err
	}
	if open != nil {
		return fmt.Errorf("open epic run already exists for %s", open.EpicID)
	}
	if err := RequireFreshRun(q, r.EpicID); err != nil {
		return err
	}
	p, err := epicplan.Preview(q, r.EpicID)
	if err != nil {
		return err
	}
	return validateApprovedPlan(q, p, r.Plan, r.Cancelled, r.Base.Commit)
}

func validateApprovedPlan(q epicplan.Queryer, p epicplan.Plan, approved epicplan.Binding, cancelled []string, commit string) error {
	if err := ValidatePlan(p); err != nil {
		return err
	}
	if approved.Snapshot == nil || approved.Snapshot.Documents == nil || !slices.Equal(CancelledTasks(p), cancelled) {
		return fmt.Errorf("pre-approval requires the full current plan")
	}
	docs := approved.Snapshot.Documents
	if len(docs.Files) > 0 && docs.Commit != commit {
		return fmt.Errorf("pre-approval documents differ from starting commit")
	}
	if slices.ContainsFunc(docs.Files, func(d epicplan.Document) bool { return d.Missing }) {
		return fmt.Errorf("pre-approval requires all linked plan documents")
	}
	binding, err := epicplan.BoundRunDocuments(q, p.EpicID, p.Binding, docs)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(binding, approved) {
		return fmt.Errorf("pre-approval plan differs from the current plan")
	}
	return nil
}

func read(q epicplan.Queryer, query string, args ...any) (*Record, error) {
	var raw string
	if err := q.QueryRow(query, args...).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	r, err := decodeRecord(raw)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func decodeRecord(raw string) (Record, error) {
	var r Record
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return r, err
	}
	if err := r.validateVersion(); err != nil {
		return r, err
	}
	return r, ValidateBranch(r.EpicID, r.Branch, r.Base.Ref)
}

func (r Record) validateVersion() error {
	if r.Version >= 0 && r.Version < RecordVersion {
		return fmt.Errorf("epic run %s contains a pre-approval record from an earlier rehearsal build; use a fresh rehearsal ledger", r.ID)
	}
	if r.Version != RecordVersion {
		return fmt.Errorf("epic run %s has unsupported pre-approval record version %d", r.ID, r.Version)
	}
	return nil
}

// Open includes paused runs. They continue to occupy the project's one slot
// until withdrawal or a later recorded terminal run decision.
func Open(q epicplan.Queryer) (*Record, error) {
	installed, err := storageInstalled(q)
	if err != nil || !installed {
		return nil, err
	}
	return read(q, `SELECT r.record_json FROM epic_runs r LEFT JOIN epic_run_withdrawals w ON w.epic_run_id=r.id WHERE w.epic_run_id IS NULL ORDER BY r.rowid LIMIT 1`)
}

func Latest(q epicplan.Queryer, epic string) (*Record, error) {
	return read(q, `SELECT record_json FROM epic_runs WHERE epic_id=? ORDER BY rowid DESC LIMIT 1`, epic)
}

func ReadWithdrawal(q epicplan.Queryer, run string) (*Withdrawal, error) {
	var raw string
	if err := q.QueryRow(`SELECT record_json FROM epic_run_withdrawals WHERE epic_run_id=?`, run).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	var w Withdrawal
	if err := json.Unmarshal([]byte(raw), &w); err != nil {
		return nil, err
	}
	return &w, nil
}

// LatestWithdrawal reports the latest run's terminal decision, if any, for
// status without making a withdrawn run an open one again.
func LatestWithdrawal(q epicplan.Queryer, epic string) (*Withdrawal, error) {
	installed, err := storageInstalled(q)
	if err != nil || !installed {
		return nil, err
	}
	run, err := Latest(q, epic)
	if err != nil || run == nil {
		return nil, err
	}
	return ReadWithdrawal(q, run.ID)
}
