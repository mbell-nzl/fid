package next

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/project"
)

// Preview preserves configured merge drivers, running them before the journal
// lock. The locked planner rechecks the default ref and all local inputs, and
// looks up this preview only for the same immutable hand-off and head.
type mergePreview struct {
	evidence *defaultconflict.Evidence
	source   policy.Source
	head     string
	state    string
}

func prepareConflict(root, handoff, head string) (mergePreview, error) {
	source, err := policy.DefaultSource(root)
	if err != nil {
		return mergePreview{}, err
	}
	state, err := project.LocalState(root, source.Commit, head)
	if err != nil {
		return mergePreview{}, err
	}
	evidence, err := defaultconflict.Inspect(root, handoff, head)
	if err != nil {
		return mergePreview{}, err
	}
	if evidence != nil && (evidence.DefaultCommit != source.Commit || evidence.DefaultRef != source.Ref) {
		return mergePreview{}, fmt.Errorf("default branch changed during merge inspection; retry next")
	}
	p := mergePreview{evidence: evidence, source: source, head: head, state: state}
	_, err = p.Recheck(root)
	return p, err
}

func (p mergePreview) Recheck(root string) (*defaultconflict.Evidence, error) {
	source, err := policy.DefaultSource(root)
	if err != nil {
		return nil, err
	}
	if source != p.source {
		return nil, fmt.Errorf("default branch changed during merge inspection; retry next")
	}
	state, err := project.LocalState(root, p.source.Commit, p.head)
	if err != nil {
		return nil, err
	}
	if state != p.state {
		return nil, fmt.Errorf("repository evidence changed during merge inspection; retry next")
	}
	return p.evidence, nil
}
