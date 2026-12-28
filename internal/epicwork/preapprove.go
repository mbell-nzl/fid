package epicwork

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/persondecision"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

type PreApprovalOptions struct {
	Options
	Runner     github.Runner
	ConfirmRun func(PreApprovalPreview) (bool, error)
}

type PreApprovalPreview struct {
	Plan           epicplan.Plan
	Base           policy.Source
	Repository     string
	Branch         string
	ProtectedPaths []string
	Documents      map[string]string
}

type RunResult struct {
	Run        epicrun.Record      `json:"run"`
	Withdrawal *epicrun.Withdrawal `json:"withdrawal,omitempty"`
	EventID    string              `json:"-"`
}

func checkRunPerson(o Options) error {
	if !policy.Allows(o.Actor, policy.PersonDecisions) {
		return &persondecision.DeniedError{Actor: o.Actor}
	}
	if strings.TrimSpace(o.Reason) == "" {
		return &persondecision.ReasonRequiredError{}
	}
	return nil
}

func PreApprove(ctx context.Context, o PreApprovalOptions) (RunResult, error) {
	if err := epicrun.RequireEnabled(); err != nil {
		return RunResult{}, err
	}
	if err := checkRunPerson(o.Options); err != nil {
		return RunResult{}, err
	}
	if o.ConfirmRun == nil {
		return RunResult{}, fmt.Errorf("pre-approval requires interactive confirmation")
	}
	preview, err := loadRunPreview(o)
	if err != nil {
		return RunResult{}, err
	}
	if _, err := observeStartingCI(ctx, o.Runner, preview); err != nil {
		return RunResult{}, err
	}
	// Keep the exact preview even if a confirmation callback modifies its copy.
	approvedPreview := encode(preview)
	yes, err := o.ConfirmRun(preview)
	if err != nil {
		return RunResult{}, err
	}
	if !yes {
		return RunResult{}, fmt.Errorf("epic pre-approval cancelled")
	}
	// Never hold the journal lock during a prompt or a GitHub request. Read
	// again after the prompt, then compare the complete local preview under
	// the lock before writing the approval.
	ci, err := observeStartingCI(ctx, o.Runner, preview)
	if err != nil {
		return RunResult{}, err
	}
	return recordPreApproval(o, approvedPreview, ci)
}

func loadRunPreview(o PreApprovalOptions) (PreApprovalPreview, error) {
	q, err := o.open()
	if err != nil {
		return PreApprovalPreview{}, err
	}
	defer func() { _ = q.Close() }()
	tx, err := q.Begin()
	if err != nil {
		return PreApprovalPreview{}, err
	}
	defer func() { _ = tx.Rollback() }()
	return runPreview(tx, o.Options)
}

func runPreview(q epicplan.Queryer, o Options) (PreApprovalPreview, error) {
	var preview PreApprovalPreview
	open, err := epicrun.Open(q)
	if err != nil {
		return preview, err
	}
	if open != nil {
		return preview, fmt.Errorf("open epic run already exists for %s", open.EpicID)
	}
	p, err := epicplan.Preview(q, o.EpicID)
	if err != nil {
		return preview, err
	}
	if err := epicrun.ValidatePlan(p); err != nil {
		return preview, err
	}
	loaded, err := policy.Load(o.WorkspaceRoot)
	if err != nil {
		return preview, err
	}
	if err := epicrun.ProtectedPaths(loaded.Effective.EpicProtectedPaths); err != nil {
		return preview, err
	}
	if loaded.Source.Commit == "" {
		return preview, fmt.Errorf("pre-approval requires the default branch commit")
	}
	repo, err := epicrun.Repository(o.WorkspaceRoot)
	if err != nil {
		return preview, err
	}
	p.Binding, err = epicplan.RunBindingAt(q, o.EpicID, o.WorkspaceRoot, loaded.Source.Commit)
	if err != nil {
		return preview, err
	}
	p.Changes = nil
	for i := range p.Tasks {
		p.Tasks[i].Accept = false
	}
	preview = PreApprovalPreview{Plan: p, Base: loaded.Source, Repository: repo.String(), Branch: "epic/" + o.EpicID, ProtectedPaths: loaded.Effective.EpicProtectedPaths, Documents: map[string]string{}}
	for _, d := range p.Binding.Snapshot.Documents.Files {
		if _, exists := preview.Documents[d.Path]; exists {
			continue
		}
		read, data, err := epicplan.ReadDocumentContent(o.WorkspaceRoot, loaded.Source.Commit, d.Path)
		if err != nil {
			return preview, err
		}
		if read.Missing || read.Digest != d.Digest || !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
			return preview, fmt.Errorf("pre-approval requires readable, committed plan document %s", d.Path)
		}
		preview.Documents[d.Path] = string(data)
	}
	return preview, nil
}

func observeStartingCI(ctx context.Context, runner github.Runner, p PreApprovalPreview) ([]github.WorkflowRun, error) {
	repo, err := github.ParseOrigin("https://github.com/" + p.Repository)
	if err != nil {
		return nil, err
	}
	client, err := github.New(repo, strings.TrimPrefix(p.Base.Ref, "origin/"), runner)
	if err != nil {
		return nil, err
	}
	ci, err := client.DefaultCommitCI(ctx, p.Base.Commit)
	if err != nil {
		return nil, err
	}
	tip, err := client.DefaultTip(ctx)
	if err != nil {
		return nil, err
	}
	if tip != p.Base.Commit {
		return nil, fmt.Errorf("default branch changed; fetch and preview the plan again")
	}
	return ci.Runs, nil
}

func recordPreApproval(o PreApprovalOptions, approvedPreview string, ci []github.WorkflowRun) (RunResult, error) {
	return writeRun(o.Options, "epic.pre-approve", func(q *sql.DB, at time.Time) (journal.Effect, RunResult, error) {
		current, err := runPreview(q, o.Options)
		if err != nil {
			return journal.Effect{}, RunResult{}, err
		}
		if encode(current) != approvedPreview {
			return journal.Effect{}, RunResult{}, fmt.Errorf("epic plan changed after preview; retry pre-approval")
		}
		id, err := journal.GenerateID("EPR", func(id string) (bool, error) {
			var count int
			err := q.QueryRow(`SELECT count(*) FROM epic_runs WHERE id=?`, id).Scan(&count)
			return count > 0, err
		})
		if err != nil {
			return journal.Effect{}, RunResult{}, err
		}
		run := epicrun.Record{ID: id, EpicID: o.EpicID, Branch: current.Branch, Base: current.Base, Repository: current.Repository, Plan: current.Plan.Binding, Cancelled: epicrun.CancelledTasks(current.Plan), ProtectedPaths: current.ProtectedPaths, CI: ci, InstallIndependent: true, Actor: o.Actor, Reason: o.Reason, At: at.Format(time.RFC3339)}
		effect := journal.Effect{Op: "insert", Table: "epic_runs", PK: map[string]any{"id": id}, Values: map[string]any{"epic_id": o.EpicID, "record_json": encode(run)}}
		return effect, RunResult{Run: run}, nil
	})
}

func Withdraw(o Options) (RunResult, error) {
	if err := checkRunPerson(o); err != nil {
		return RunResult{}, err
	}
	return writeRun(o, "epic.withdraw", func(q *sql.DB, at time.Time) (journal.Effect, RunResult, error) {
		run, err := epicrun.Latest(q, o.EpicID)
		if err != nil {
			return journal.Effect{}, RunResult{}, err
		}
		if run == nil {
			return journal.Effect{}, RunResult{}, fmt.Errorf("epic has no pre-approved run")
		}
		prior, err := epicrun.ReadWithdrawal(q, run.ID)
		if err != nil {
			return journal.Effect{}, RunResult{}, err
		}
		if prior != nil {
			return journal.Effect{}, RunResult{}, fmt.Errorf("pre-approval already withdrawn by %s at %s", prior.Actor, prior.At)
		}
		w := epicrun.Withdrawal{RunID: run.ID, EpicID: o.EpicID, Actor: o.Actor, Reason: o.Reason, At: at.Format(time.RFC3339)}
		return journal.Effect{Op: "insert", Table: "epic_run_withdrawals", PK: map[string]any{"epic_run_id": run.ID}, Values: map[string]any{"record_json": encode(w)}}, RunResult{Run: *run, Withdrawal: &w}, nil
	})
}

func writeRun(o Options, operation string, prepare func(*sql.DB, time.Time) (journal.Effect, RunResult, error)) (RunResult, error) {
	var result RunResult
	err := journal.WithLock(o.WorkspaceRoot, journal.LockOwner{Command: "fid " + strings.ReplaceAll(operation, ".", " ")}, func(lock *journal.WriteLock) error {
		if _, err := journal.EnsureProjectionFreshWithLock(lock, o.MigrationsFS); err != nil {
			return err
		}
		q, err := reviewwork.OpenProjection(o.WorkspaceRoot)
		if err != nil {
			return err
		}
		defer func() { _ = q.Close() }()
		at := o.now()
		effect, r, err := prepare(q, at)
		if err != nil {
			return err
		}
		agg := journal.Aggregate{Type: "epic", ID: o.EpicID}
		agg.Sequence, err = journal.NextAggregateSequence(filepath.Join(config.LedgerDir(o.WorkspaceRoot), config.JournalDirName), agg)
		if err != nil {
			return err
		}
		typ, actor, _ := strings.Cut(o.Actor, ":")
		event := journal.Event{EventSchema: 2, EventType: operation, CommandName: operation, OccurredAt: at, Aggregate: agg, ActorV2: journal.EventActor{ActorType: typ, ActorID: actor, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"}, Effects: []journal.Effect{effect}}
		appended, err := journal.CommitEvent(lock, q, event)
		result = r
		result.EventID = appended.EventID
		return err
	})
	return result, err
}
