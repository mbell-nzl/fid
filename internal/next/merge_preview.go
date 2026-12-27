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
	inspection defaultconflict.Inspection
	head       string
	state      string
}

func prepareConflict(root, handoff, base, head string) (mergePreview, error) {
	source, err := policy.DefaultSource(root)
	if err != nil {
		return mergePreview{}, err
	}
	state, err := project.LocalState(root, source.Commit, head)
	if err != nil {
		return mergePreview{}, err
	}
	inspection, err := defaultconflict.InspectMerge(root, handoff, base, head)
	if err != nil {
		return mergePreview{}, err
	}
	if inspection.Source != source {
		return mergePreview{}, fmt.Errorf("default branch changed during merge inspection; retry next")
	}
	p := mergePreview{inspection: inspection, head: head, state: state}
	_, err = p.Recheck(root)
	return p, err
}

func (p mergePreview) Recheck(root string) (defaultconflict.Inspection, error) {
	source, err := policy.DefaultSource(root)
	if err != nil {
		return defaultconflict.Inspection{}, err
	}
	if source != p.inspection.Source {
		return defaultconflict.Inspection{}, fmt.Errorf("default branch changed during merge inspection; retry next")
	}
	state, err := project.LocalState(root, p.inspection.Source.Commit, p.head)
	if err != nil {
		return defaultconflict.Inspection{}, err
	}
	if state != p.state {
		return defaultconflict.Inspection{}, fmt.Errorf("repository evidence changed during merge inspection; retry next")
	}
	return p.inspection, nil
}
