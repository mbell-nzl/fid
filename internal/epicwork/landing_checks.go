package epicwork

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/project"
)

func runLandingChecks(ctx context.Context, o Options, plan epiclanding.Evidence) error {
	b := *plan.Binding
	loaded, err := policy.Load(o.WorkspaceRoot)
	if err != nil {
		return err
	}
	if loaded.Source.Commit != b.Base {
		return fmt.Errorf("default branch changed before landing checks")
	}
	for _, name := range plan.MissingChecks {
		// Keep a failed receipt current throughout CI polling. A cancelled
		// execution or missing artifact from a counting pass can be collected again.
		if !o.RetryFailedLandingChecks && slices.ContainsFunc(plan.Records, func(r epiclanding.View) bool {
			return r.Current && r.Check != nil && r.Check.Name == name &&
				!r.Check.Result.Counts && r.Check.Result.Outcome != "cancelled"
		}) {
			continue
		}
		definition := checkrecord.DefinitionFor(loaded.Effective.Checks[name])
		if err := runLandingCheck(ctx, o, b, name, definition); err != nil {
			return err
		}
	}
	return nil
}

// Each check gets its own clean checkout: even a failed, mutating check
// cannot change the version on which another check starts.
func runLandingCheck(ctx context.Context, o Options, b epicrecord.LandingBinding, name string, definition checkrecord.Definition) (returnErr error) {
	base, err := os.MkdirTemp("", "fid-epic-landing-")
	if err != nil {
		return err
	}
	defer func() { returnErr = errors.Join(returnErr, os.RemoveAll(base)) }()
	root := filepath.Join(base, "checkout")
	if _, err := git(o.WorkspaceRoot, "clone", "--local", "--shared", "--no-checkout", "--", o.WorkspaceRoot, root); err != nil {
		return err
	}
	if _, err := git(root, "-c", "core.hooksPath=/dev/null", "checkout", "--detach", b.Head); err != nil {
		return err
	}
	start, err := project.ObserveRepository(root)
	if err != nil {
		return err
	}
	initial := checkrecord.Tree{Head: start.HeadOID, Tree: start.TreeOID, Dirty: start.Dirty, DirtyDigest: start.DirtyDigest}
	if initial != (checkrecord.Tree{Head: b.Head, Tree: b.Tree}) {
		return fmt.Errorf("landing check checkout differs from the clean epic head")
	}
	process, err := o.executeCheck(ctx, root, name, definition)
	if err != nil {
		return err
	}
	end, err := project.ObserveRepository(root)
	if err != nil {
		return err
	}
	process.Tree = checkrecord.Tree{Head: end.HeadOID, Tree: end.TreeOID, Dirty: end.Dirty, DirtyDigest: end.DirtyDigest}
	process.FinishedAt = o.now().Format(time.RFC3339)
	check := &epiclanding.Check{Name: name, Definition: definition, Start: initial, Result: process.Result}
	return writeLandingRecord(o, epiclanding.Record{Binding: b, Check: check}, root)
}
