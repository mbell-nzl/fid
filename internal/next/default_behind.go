package next

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/mergeready"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// A clean local merge can still require an update to a reviewed hand-off.
// Use the same recorded-evidence predicate as journal admission.
func defaultBehind(options Options, conn reviewrecord.Queryer, s doneeval.Snapshot, source policy.Source) (*defaultconflict.Record, error) {
	loaded, err := policy.Load(options.WorkspaceRoot)
	if err != nil {
		return nil, err
	}
	ready, err := mergeready.RecordedEvidence(conn, s.Task.ID, s.Fingerprint, loaded.Effective, loaded.Source.Commit)
	if err != nil || !ready.DefaultBehind() {
		return nil, err
	}
	if loaded.Source != source {
		return nil, fmt.Errorf("default branch changed during merge inspection; retry next")
	}
	// A claim uses a cached pre-lock merge preview. Recheck it after loading
	// policy too, so a newer default cannot be paired with an older preview.
	if options.inspectMerge != nil {
		if _, err := options.inspectMerge(options.WorkspaceRoot, s.Handoff.ID, s.Handoff.Base, s.Handoff.Head); err != nil {
			return nil, err
		}
	}
	return &defaultconflict.Record{
		Evidence: defaultconflict.Evidence{Cause: "default-behind", DefaultRef: loaded.Source.Ref, DefaultCommit: loaded.Source.Commit, HandoffID: s.Handoff.ID, Head: s.Handoff.Head, ConflictingPaths: []string{}},
		Binding:  s.Fingerprint, Policy: &loaded.Effective,
	}, nil
}
