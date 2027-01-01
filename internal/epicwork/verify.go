package epicwork

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/checkrun"
	"github.com/mbell-nzl/fid/internal/checkrun/checkslots"
	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/operationlock"
	"github.com/mbell-nzl/fid/internal/persondecision"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/project"
)

func git(root string, args ...string) (string, error) {
	c := exec.Command("git", append([]string{"-C", root}, args...)...)
	c.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1")
	out, err := c.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func verifiedCommit(q epicplan.Queryer, o Options, target *epicrecord.LandingBinding) (string, []string, error) {
	commit := ""
	if target == nil {
		source, err := policy.DefaultSource(o.WorkspaceRoot)
		if err != nil {
			return "", nil, err
		}
		commit = source.Commit
	} else {
		commit = target.Head
	}
	merges, err := epicplan.Merges(q, o.EpicID)
	if err != nil {
		return "", nil, err
	}
	for _, merge := range merges {
		if _, err := git(o.WorkspaceRoot, "merge-base", "--is-ancestor", merge, commit); err != nil {
			return "", nil, fmt.Errorf("default-branch commit does not contain epic merge %s: %w", merge, err)
		}
	}
	return commit, merges, nil
}

func passEffect(o Options, q *sql.DB, v epicplan.Validation, p epicplan.Pass) (journal.Effect, error) {
	id, err := journal.GenerateID("EVR", func(candidate string) (bool, error) {
		var n int
		err := q.QueryRow(`SELECT count(*) FROM epic_validation_results WHERE id=?`, candidate).Scan(&n)
		return n > 0, err
	})
	if err != nil {
		return journal.Effect{}, err
	}
	p.ID = id
	return journal.Effect{Op: "insert", Table: "epic_validation_results", PK: map[string]any{"id": id}, Values: map[string]any{"epic_id": o.EpicID, "ordinal": v.Ordinal, "generation": v.Generation, "record_json": encode(p)}}, nil
}

// Placeholder validation belongs to command admission. Historical decisions
// retain their recorded reasons on journal replay.
var passPlaceholder = regexp.MustCompile(`<\p{L}[^<>]*>`)

func Pass(o Options) (Result, error) {
	o = o.frozen()
	if !policy.Allows(o.Actor, policy.PersonDecisions) {
		return Result{}, &persondecision.DeniedError{Actor: o.Actor}
	}
	if strings.TrimSpace(o.Reason) == "" {
		return Result{}, &persondecision.ReasonRequiredError{}
	}
	if placeholder := passPlaceholder.FindString(o.Reason); placeholder != "" {
		return Result{}, fmt.Errorf("reason contains an unfilled placeholder %q", placeholder)
	}
	return o.write("epic.validation.pass", func(q *sql.DB) ([]journal.Effect, Result, error) {
		p, err := epicplan.Preview(q, o.EpicID)
		if err != nil {
			return nil, Result{}, err
		}
		var v epicplan.Validation
		for _, candidate := range p.Validations {
			if candidate.ID == o.ValidationID {
				v = candidate
			}
		}
		if v.ID == "" {
			return nil, Result{}, fmt.Errorf("validation not found: %s", o.ValidationID)
		}
		if strings.HasPrefix(v.Verifier, "check:") {
			return nil, Result{}, fmt.Errorf("fid must verify check validations")
		}
		target, err := epiclanding.Target(q, o.WorkspaceRoot, o.EpicID)
		if err != nil {
			return nil, Result{}, err
		}
		if target != nil && v.AfterLanding != "" {
			return nil, Result{}, fmt.Errorf("validation due after landing cannot pass before landing")
		}
		commit, merges, err := verifiedCommit(q, o, target)
		if err != nil {
			return nil, Result{}, err
		}
		if v.AfterLanding != "" {
			if err := epicplan.RequireLanding(q, o.EpicID, merges); err != nil {
				return nil, Result{}, err
			}
		}
		var recipeDigest string
		if v.Verifier == "human" {
			recipeCommit := commit
			if target != nil {
				recipeCommit = target.Base
			}
			document, err := epicplan.ReadDocument(o.WorkspaceRoot, recipeCommit, v.Recipe)
			if err != nil {
				return nil, Result{}, err
			}
			if document.Missing {
				return nil, Result{}, fmt.Errorf("recipe %s must exist as a regular file in %s", v.Recipe, recipeCommit)
			}
			recipeDigest = document.Digest
		}
		id, decision, err := persondecision.Effect(q, "pass-validation", o.Actor, "epic", o.EpicID, o.Reason, o.now())
		if err != nil {
			return nil, Result{}, err
		}
		pass := epicplan.Pass{Landing: target, EpicID: o.EpicID, ValidationID: v.ID, Generation: v.Generation, Commit: commit, Merges: merges, Actor: o.Actor, At: o.now().Format(time.RFC3339), Outcome: "passed", DecisionID: id, RecipeDigest: recipeDigest}
		decision.Values["binding_id"] = v.ID
		decision.Values["binding_json"] = encode(pass)
		e, err := passEffect(o, q, v, pass)
		if err != nil {
			return nil, Result{}, err
		}
		return []journal.Effect{decision, e}, Result{Landing: target, EpicID: o.EpicID, DecisionID: id, At: pass.At}, nil
	})
}

func Verify(ctx context.Context, o Options) (reply Result, returnErr error) {
	if o.IdempotencyKey == "" {
		return Result{}, fmt.Errorf("verify requires an idempotency key")
	}
	if !policy.Allows(o.Actor, policy.WorkSet) {
		return Result{}, &persondecision.DeniedError{Actor: o.Actor}
	}
	req, err := o.request("epic.validation.verify")
	if err != nil {
		return Result{}, err
	}
	release, err := operationlock.Acquire(ctx, o.WorkspaceRoot, req.OperationScope+":"+o.IdempotencyKey)
	if err != nil {
		return Result{}, err
	}
	defer release()
	q, err := o.open()
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = q.Close() }()
	prior, found, err := journal.ReplayIdempotent(q, req)
	if err != nil {
		return Result{}, err
	}
	if found {
		var r Result
		err = json.Unmarshal([]byte(prior.ResultJSON), &r)
		r.EventID = prior.EventID
		return r, err
	}
	target, err := verificationTarget(q, o)
	if err != nil {
		return Result{}, err
	}
	p, err := epicplan.Preview(q, o.EpicID)
	if err != nil {
		return Result{}, err
	}
	commit, merges, err := verifiedCommit(q, o, target)
	if err != nil {
		return Result{}, err
	}
	if target == nil && slices.ContainsFunc(p.Validations, func(v epicplan.Validation) bool {
		return v.AfterLanding != "" && strings.HasPrefix(v.Verifier, "check:")
	}) {
		if err := epicplan.RequireLanding(q, o.EpicID, merges); err != nil {
			return Result{}, err
		}
	}
	loaded, err := policy.Load(o.WorkspaceRoot)
	if err != nil {
		return Result{}, err
	}
	policyCommit := commit
	if target != nil {
		policyCommit = target.Base
	}
	if loaded.Source.Commit != policyCommit {
		return Result{}, fmt.Errorf("default-branch policy changed; retry verify")
	}
	base, err := os.MkdirTemp("", "fid-epic-verify-")
	if err != nil {
		return Result{}, err
	}
	defer func() {
		if err := os.RemoveAll(base); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("remove verification checkout: %w", err))
		}
	}()
	root := filepath.Join(base, "checkout")
	// Go's VCS stamping searches for a .git directory, skipping a linked
	// worktree's .git file. A local shared clone stops that search here and
	// borrows the workspace's objects without fetching or copying its ledger.
	if _, err := git(o.WorkspaceRoot, "clone", "--local", "--shared", "--no-checkout", "--", o.WorkspaceRoot, root); err != nil {
		return Result{}, err
	}
	if _, err := git(root, "-c", "core.hooksPath=/dev/null", "checkout", "--detach", commit); err != nil {
		return Result{}, err
	}
	results := []epicplan.Pass{}
	artifactEffects := []journal.Effect{}
	for _, v := range p.Validations {
		name, ok := strings.CutPrefix(v.Verifier, "check:")
		if !ok || target != nil && v.AfterLanding != "" {
			continue
		}
		check, ok := loaded.Effective.Checks[name]
		if !ok {
			return Result{}, fmt.Errorf("unknown check in default-branch policy: %s", name)
		}
		definition := checkrecord.DefinitionFor(check)
		before, err := project.ObserveRepository(root)
		if err != nil {
			return Result{}, err
		}
		process, err := o.executeCheck(ctx, root, name, definition)
		if err != nil {
			return Result{}, err
		}
		after, err := project.ObserveRepository(root)
		if err != nil {
			return Result{}, err
		}
		process.Tree = checkrecord.Tree{Head: after.HeadOID, Tree: after.TreeOID, Dirty: after.Dirty, DirtyDigest: after.DirtyDigest}
		process.FinishedAt = o.now().Format(time.RFC3339)
		start := checkrecord.Tree{Head: before.HeadOID, Tree: before.TreeOID, Dirty: before.Dirty, DirtyDigest: before.DirtyDigest}
		if err := keepArtifacts(o, q, root, &process.Result, &definition, &artifactEffects); err != nil {
			return Result{}, err
		}
		if target != nil {
			process.Reasons = epiclanding.Qualification(*target, start, process.Result)
		} else {
			process.Reasons = checkrecord.Qualification(start, process.Tree, process.Outcome, true, len(process.RefusedArtifacts) == 0)
		}
		process.Counts = process.Outcome == "passed" && len(process.Reasons) == 0
		outcome := "failed"
		if process.Counts {
			outcome = "passed"
		}
		results = append(results, epicplan.Pass{Landing: target, EpicID: o.EpicID, ValidationID: v.ID, Generation: v.Generation, Commit: commit, Merges: merges, Actor: o.Actor, At: o.now().Format(time.RFC3339), Outcome: outcome, Check: &process.Result, Definition: &definition})
	}
	o = o.frozen()
	for i := range results {
		results[i].At = o.now().Format(time.RFC3339)
	}
	return o.write("epic.validation.verify", func(q *sql.DB) ([]journal.Effect, Result, error) {
		current, err := epicplan.Preview(q, o.EpicID)
		if err != nil {
			return nil, Result{}, err
		}
		freshTarget, err := verificationTarget(q, o)
		if err != nil {
			return nil, Result{}, err
		}
		nowMerges, err := epicplan.Merges(q, o.EpicID)
		if err != nil {
			return nil, Result{}, err
		}
		if !reflect.DeepEqual(target, freshTarget) || current.Binding.Generation != p.Binding.Generation || !slices.Equal(current.Validations, p.Validations) || !slices.Equal(merges, nowMerges) {
			return nil, Result{}, fmt.Errorf("epic changed during verification; retry")
		}
		effects := append([]journal.Effect{}, artifactEffects...)
		for i, pass := range results {
			var v epicplan.Validation
			for _, candidate := range p.Validations {
				if candidate.ID == pass.ValidationID {
					v = candidate
				}
			}
			e, err := passEffect(o, q, v, pass)
			if err != nil {
				return nil, Result{}, err
			}
			pass.ID = e.PK["id"].(string)
			results[i] = pass
			effects = append(effects, e)
		}
		return effects, Result{Landing: target, EpicID: o.EpicID, Checks: results, At: o.now().Format(time.RFC3339)}, nil
	})
}

// Epic validation shares the same ledger slots as task checks, including
// checks run from its separate temporary verification checkout.
func (o Options) executeCheck(ctx context.Context, root, name string, definition checkrecord.Definition) (checkrun.ProcessResult, error) {
	slot, err := checkslots.Acquire(ctx, o.WorkspaceRoot, checkslots.Info{TaskID: o.EpicID, Check: name, Worktree: root}, o.Waiting)
	if err != nil {
		return checkrun.ProcessResult{}, err
	}
	defer slot.Release()
	return checkrun.ExecuteProcess(ctx, checkrun.ProcessOptions{Root: root, Definition: definition, Version: checkrun.Version(), Slot: slot})
}

// verificationTarget retains the ordinary epic gate and uses the separate
// run gate while a pre-approval is open.
func verificationTarget(q epicplan.Queryer, o Options) (*epicrecord.LandingBinding, error) {
	target, err := epiclanding.Target(q, o.WorkspaceRoot, o.EpicID)
	if err != nil || target != nil {
		return target, err
	}
	eligible, err := epicrecord.ReadEligibility(q, o.EpicID)
	if err != nil {
		return nil, err
	}
	if !eligible.CanClose() {
		return nil, fmt.Errorf("verify requires an open epic with no open tasks")
	}
	return nil, nil
}
