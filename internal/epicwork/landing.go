package epicwork

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/operationlock"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/policysnapshot"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func LandingPlan(o Options, runID string) (epiclanding.Evidence, error) {
	if err := epicrun.RequireEnabled(); err != nil {
		return epiclanding.Evidence{}, err
	}
	if !policy.Allows(o.Actor, policy.WorkSet) {
		return epiclanding.Evidence{}, fmt.Errorf("collecting epic evidence requires a work actor")
	}
	q, cleanup, err := journal.OpenReadOnlyProjection(o.WorkspaceRoot, o.MigrationsFS)
	if err != nil {
		return epiclanding.Evidence{}, err
	}
	defer cleanup()
	tx, err := q.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return epiclanding.Evidence{}, err
	}
	defer func() { _ = tx.Rollback() }()
	return epiclanding.Plan(tx, o.WorkspaceRoot, o.EpicID, runID)
}

// CollectLanding runs missing Assured checks in isolated checkouts, retaining
// current failures unless explicitly retried, and observes CI on the draft.
// It returns evidence, never merge permission.
// The caller must supply the same endpoints it used to find the draft.
func CollectLanding(ctx context.Context, o Options, runID, head, base, pr string, runner github.Runner) (epiclanding.Evidence, error) {
	if err := epicrun.RequireEnabled(); err != nil {
		return epiclanding.Evidence{}, err
	}
	if !policy.Allows(o.Actor, policy.WorkSet) {
		return epiclanding.Evidence{}, fmt.Errorf("collecting epic evidence requires a work actor")
	}
	release, err := operationlock.Acquire(ctx, o.WorkspaceRoot, "landing:"+runID)
	if err != nil {
		return epiclanding.Evidence{}, err
	}
	defer release()
	plan, err := LandingPlan(o, runID)
	if err != nil {
		return plan, err
	}
	if plan.Binding == nil || plan.Binding.Head != head || plan.Binding.Base != base {
		return plan, fmt.Errorf("landing draft requires the current epic and default branch tips")
	}
	b := *plan.Binding
	client, target, err := landingClients(ctx, o, b, runner)
	if err != nil {
		return plan, err
	}
	observed, err := landingPR(ctx, client, target, b, pr)
	if err != nil {
		return plan, err
	}
	if err := runLandingChecks(ctx, o, plan); err != nil {
		return plan, err
	}
	ci, err := observeLandingCI(ctx, o, b, client, target, observed, runner)
	if err != nil {
		var failed *github.EpicWorkflowFailed
		if errors.As(err, &failed) {
			current, planErr := LandingPlan(o, runID)
			if planErr != nil {
				return plan, planErr
			}
			fixed, fixErr := scheduleLandingFix(ctx, o, current, b, pr, true, runner)
			var waiting *github.EpicCIWaiting
			if errors.As(fixErr, &waiting) {
				return landingWaitingPlan(o, runID)
			}
			if fixErr != nil {
				return plan, errors.Join(err, fixErr)
			}
			return fixed, nil
		}
		var waiting *github.EpicCIWaiting
		if !errors.As(err, &waiting) {
			return plan, err
		}
		return landingWaitingPlan(o, runID)
	}
	plan, err = LandingPlan(o, runID)
	if err != nil {
		return plan, err
	}
	for _, r := range plan.Records {
		if r.Current && reflect.DeepEqual(r.CI, &ci) {
			return returnLandingReviewFix(ctx, o, plan, b, pr, runner)
		}
	}
	if err := writeLandingRecord(o, epiclanding.Record{Binding: b, CI: &ci}, ""); err != nil {
		return plan, err
	}
	plan, err = LandingPlan(o, runID)
	if err != nil {
		return plan, err
	}
	return returnLandingReviewFix(ctx, o, plan, b, pr, runner)
}

func landingWaitingPlan(o Options, runID string) (epiclanding.Evidence, error) {
	plan, err := LandingPlan(o, runID)
	if err == nil && plan.Binding != nil {
		plan.State, plan.CICurrent = "waiting-ci", false
	}
	return plan, err
}

func returnLandingReviewFix(ctx context.Context, o Options, plan epiclanding.Evidence, b epicrecord.LandingBinding, pr string, runner github.Runner) (epiclanding.Evidence, error) {
	if plan.WholeReview == nil || plan.WholeReview.Next != "changes" {
		return plan, nil
	}
	return scheduleLandingFix(ctx, o, plan, b, pr, false, runner)
}

func scheduleLandingFix(ctx context.Context, o Options, plan epiclanding.Evidence, b epicrecord.LandingBinding, pr string, failedCI bool, runner github.Runner) (epiclanding.Evidence, error) {
	request := mergework.LandingFixRequest{PR: pr, FailedCI: failedCI}
	if plan.WholeReview != nil && plan.WholeReview.Next == "changes" {
		for _, r := range plan.WholeReview.Records {
			if (r.Kind == epicreview.Primary || r.Kind == epicreview.Separate) && r.Review.Verdict == "CHANGES" {
				request.ReviewID = r.ID
				break
			}
		}
		if request.ReviewID == "" {
			return plan, fmt.Errorf("missing whole-epic changes review")
		}
	}
	repair, err := mergework.RecordLandingFix(ctx, mergeOptions(o), b, request, runner)
	if err != nil {
		return plan, err
	}
	plan.State, plan.RepairID, plan.CICurrent = "repair", repair.Update.RepairID, false
	return plan, nil
}

func landingClients(ctx context.Context, o Options, b epicrecord.LandingBinding, runner github.Runner) (*github.Client, string, error) {
	history, err := mergework.VerifiedEpicRunBranches(ctx, mergeOptions(o), b.EpicID, b.RunID, runner)
	if err != nil {
		return nil, "", err
	}
	if history.Default.Commit != b.Base || history.Epic.Commit != b.Head || history.ApprovalID != b.ApprovalID {
		return nil, "", fmt.Errorf("epic landing branches or approval changed")
	}
	repo, err := github.ParseOrigin("https://github.com/" + history.Repository)
	if err != nil {
		return nil, "", err
	}
	main, err := github.New(repo, strings.TrimPrefix(history.Default.Ref, "origin/"), runner)
	if err != nil {
		return nil, "", err
	}
	return main, strings.TrimPrefix(history.Epic.Ref, "origin/"), nil
}

func mergeOptions(o Options) mergework.Options {
	return mergework.Options{WorkspaceRoot: o.WorkspaceRoot, MigrationsFS: o.MigrationsFS, Actor: o.Actor, Clock: o.Clock}
}

func landingPR(ctx context.Context, client *github.Client, target string, b epicrecord.LandingBinding, pr string) (github.PullRequest, error) {
	observed, err := client.EpicLandingPR(ctx, pr)
	if err != nil {
		return observed, err
	}
	if observed.HeadRef != target || observed.HeadSHA != b.Head || observed.BaseSHA != b.Base {
		return observed, fmt.Errorf("landing PR differs from the epic's exact branch and tips")
	}
	return observed, nil
}

func observeLandingCI(ctx context.Context, o Options, b epicrecord.LandingBinding, client *github.Client, target string, pr github.PullRequest, runner github.Runner) (epiclanding.CI, error) {
	loaded, err := policy.Load(o.WorkspaceRoot)
	if err != nil {
		return epiclanding.CI{}, err
	}
	required := loaded.Effective.RequiredGitHubChecks
	if loaded.Source.Commit != b.Base || len(required) == 0 {
		return epiclanding.CI{}, fmt.Errorf("landing CI requires current configured GitHub checks")
	}
	epic, err := github.New(pr.BaseRepository, target, runner)
	if err != nil {
		return epiclanding.CI{}, err
	}
	for _, branch := range []*github.Client{client, epic} {
		if err := branch.RequireEpicRules(ctx); err != nil {
			return epiclanding.CI{}, err
		}
	}
	mainCI, err := client.DefaultCommitCI(ctx, b.Base)
	if err != nil {
		return epiclanding.CI{}, err
	}
	ci, err := client.EpicPRCI(ctx, pr, b.Tree, required)
	if err != nil {
		return epiclanding.CI{}, err
	}
	if _, _, err := landingClients(ctx, o, b, runner); err != nil {
		return epiclanding.CI{}, err
	}
	fresh, err := landingPR(ctx, client, target, b, pr.URL)
	if err != nil {
		return epiclanding.CI{}, err
	}
	if !reflect.DeepEqual(pr, fresh) {
		return epiclanding.CI{}, fmt.Errorf("landing PR changed during CI observation")
	}
	return epiclanding.CI{PR: pr.URL, RequiredChecks: slices.Clone(required), Result: ci, DefaultCI: mainCI.Runs}, nil
}

func writeLandingRecord(o Options, r epiclanding.Record, root string) error {
	return journal.WithLock(o.WorkspaceRoot, journal.LockOwner{Command: journal.EpicLandingEvidenceFamily}, func(lock *journal.WriteLock) error {
		if _, err := journal.EnsureProjectionFreshWithLock(lock, o.MigrationsFS); err != nil {
			return err
		}
		q, err := reviewwork.OpenProjection(o.WorkspaceRoot)
		if err != nil {
			return err
		}
		defer func() { _ = q.Close() }()
		plan, err := epiclanding.Plan(q, o.WorkspaceRoot, o.EpicID, r.Binding.RunID)
		if err != nil {
			return err
		}
		if plan.Binding == nil || *plan.Binding != r.Binding {
			return fmt.Errorf("epic landing binding changed during evidence collection")
		}
		effects := []journal.Effect{}
		if r.Check != nil {
			c := r.Check
			if !slices.Contains(plan.RequiredChecks, c.Name) {
				return fmt.Errorf("landing check is no longer required")
			}
			if err := keepArtifacts(o, q, root, &c.Result, &c.Definition, &effects); err != nil {
				return err
			}
			c.Result.Reasons = epiclanding.Qualification(r.Binding, c.Start, c.Result)
			c.Result.Counts = c.Result.Outcome == "passed" && len(c.Result.Reasons) == 0
		}
		r.ID, err = journal.GenerateID("ELE", func(id string) (bool, error) {
			var exists bool
			err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM epic_landing_evidence WHERE id=?)`, id).Scan(&exists)
			return exists, err
		})
		if err != nil {
			return err
		}
		at := o.now()
		r.Actor, r.At = o.Actor, at.Format(time.RFC3339)
		if r.CI != nil {
			if err := bindLandingRequirements(lock, q, o.WorkspaceRoot, &r, at); err != nil {
				return err
			}
		}
		effect, err := journal.EpicLandingEvidenceEffect(r)
		if err != nil {
			return err
		}
		actorType, actorID, _ := strings.Cut(o.Actor, ":")
		event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: journal.EpicLandingEvidenceFamily, CommandName: journal.EpicLandingEvidenceFamily,
			Aggregate: journal.Aggregate{Type: "epic-landing-evidence", ID: r.ID, Sequence: 1}, OccurredAt: at,
			ActorV2: journal.EventActor{ActorType: actorType, ActorID: actorID, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"},
			Effects: append(effects, effect)}
		_, err = journal.CommitEvent(lock, q, event)
		return err
	})
}

// Freeze the requirements alongside the CI observation, before any reviewer
// can submit an opinion. The live plan has already checked the same endpoints.
func bindLandingRequirements(lock *journal.WriteLock, q *sql.DB, root string, r *epiclanding.Record, at time.Time) error {
	loaded, err := policy.Load(root)
	if err != nil {
		return err
	}
	if loaded.Source.Commit != r.Binding.Base {
		return fmt.Errorf("default branch changed while recording landing CI")
	}
	paths, err := policy.ChangedPaths(root, r.Binding.Base, r.Binding.Head)
	if err != nil {
		return err
	}
	if err := policysnapshot.Ensure(lock, q, loaded, at); err != nil {
		return err
	}
	requirements := epiclanding.Requirements{PolicyDigest: loaded.Effective.Digest(), Paths: policy.PathBytes(paths)}
	if err := q.QueryRow(`SELECT max(sequence) FROM policy_snapshots`).Scan(&requirements.PolicySnapshot); err != nil {
		return err
	}
	r.Requirements = &requirements
	return nil
}
