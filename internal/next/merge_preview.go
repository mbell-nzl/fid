package next

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/project"
)

// Preview preserves configured merge drivers, running them before the journal
// lock. The locked planner rechecks the target ref and all local inputs, and
// looks up this preview only for the same immutable hand-off and head.
type mergePreview struct {
	evidence *defaultconflict.Evidence
	source   policy.Source
	head     string
	state    string
}

func prepareConflict(root, handoff, head string, target *epicrecord.TaskTarget) (mergePreview, error) {
	source, err := policy.ComparisonSource(root, target)
	if err != nil {
		return mergePreview{}, err
	}
	state, err := project.LocalState(root, source.Commit, head)
	if err != nil {
		return mergePreview{}, err
	}
	inspected, evidence, err := defaultconflict.InspectTarget(root, handoff, head, target)
	if err != nil {
		return mergePreview{}, err
	}
	if inspected != source {
		return mergePreview{}, fmt.Errorf("%s changed during merge inspection; retry next", source.Ref)
	}
	p := mergePreview{evidence: evidence, source: source, head: head, state: state}
	_, _, err = p.Recheck(root, target)
	return p, err
}

func (p mergePreview) Recheck(root string, target *epicrecord.TaskTarget) (policy.Source, *defaultconflict.Evidence, error) {
	source, err := policy.ComparisonSource(root, target)
	if err != nil {
		return policy.Source{}, nil, err
	}
	if source != p.source {
		return policy.Source{}, nil, fmt.Errorf("%s changed during merge inspection; retry next", source.Ref)
	}
	state, err := project.LocalState(root, p.source.Commit, p.head)
	if err != nil {
		return policy.Source{}, nil, err
	}
	if state != p.state {
		return policy.Source{}, nil, fmt.Errorf("repository evidence changed during merge inspection; retry next")
	}
	return p.source, p.evidence, nil
}
