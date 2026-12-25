package issues

import "github.com/mbell-nzl/fid/internal/journal"

func buildIssueUpdateChanges(current issueUpdateState, request normalizedUpdateRequest) (map[string]any, map[string]any, map[string]any, []FieldChange) {
	values := make(map[string]any)
	preconditions := make(map[string]any)
	prior := make(map[string]any)
	changes := make([]FieldChange, 0, 8)

	if request.lane != nil && !sameOptionalString(current.Lane, request.lane) {
		values["lane"] = *request.lane
		preconditions["lane"] = stringPointerValue(current.Lane)
		prior["lane"] = stringPointerValue(current.Lane)
		changes = append(changes, FieldChange{Field: "lane", From: stringPointerValue(current.Lane), To: *request.lane})
	}
	if request.title != nil && current.Title != *request.title {
		values["title"] = *request.title
		preconditions["title"] = current.Title
		prior["title"] = current.Title
		changes = append(changes, FieldChange{Field: "title", From: current.Title, To: *request.title})
	}
	if (request.summary != nil || request.clearSummary) && !sameOptionalString(current.Summary, request.summary) {
		from, to := stringPointerValue(current.Summary), stringPointerValue(request.summary)
		values["summary"] = to
		preconditions["summary"] = from
		prior["summary"] = from
		changes = append(changes, FieldChange{Field: "summary", From: from, To: to})
	}
	if (request.priority != nil || request.clearPriority) && !sameOptionalInt(current.Priority, request.priority) {
		from, to := intPointerValue(current.Priority), intPointerValue(request.priority)
		values["priority"] = to
		preconditions["priority"] = from
		prior["priority"] = from
		changes = append(changes, FieldChange{Field: "priority", From: from, To: to})
	}
	if (request.specMDPath != nil || request.clearSpecMD) && !sameOptionalString(current.SpecMDPath, request.specMDPath) {
		from, to := stringPointerValue(current.SpecMDPath), stringPointerValue(request.specMDPath)
		values["spec_md_path"] = to
		preconditions["spec_md_path"] = from
		prior["spec_md_path"] = from
		changes = append(changes, FieldChange{Field: "spec_md_path", From: from, To: to})
	}
	return values, preconditions, prior, changes
}

func buildLabelEffects(issueID string, current []string, desired *[]string) ([]journal.Effect, bool, FieldChange) {
	if desired == nil {
		return nil, false, FieldChange{}
	}
	if sameStringSlice(current, *desired) {
		return nil, false, FieldChange{}
	}

	currentSet := make(map[string]bool, len(current))
	for _, label := range current {
		currentSet[label] = true
	}
	desiredSet := make(map[string]bool, len(*desired))
	for _, label := range *desired {
		desiredSet[label] = true
	}

	effects := make([]journal.Effect, 0, len(current)+len(*desired))
	for _, label := range current {
		if desiredSet[label] {
			continue
		}
		effects = append(effects, journal.Effect{
			Op:    "delete",
			Table: "issue_labels",
			PK: map[string]any{
				"issue_id": issueID,
				"label":    label,
			},
		})
	}
	for _, label := range *desired {
		if currentSet[label] {
			continue
		}
		effects = append(effects, journal.Effect{
			Op:    "insert",
			Table: "issue_labels",
			PK: map[string]any{
				"issue_id": issueID,
				"label":    label,
			},
			Values: map[string]any{},
		})
	}

	return effects, true, FieldChange{
		Field: "labels",
		From:  append([]string(nil), current...),
		To:    append([]string(nil), (*desired)...),
	}
}

func activityDetailChanges(changes []FieldChange) []map[string]any {
	details := make([]map[string]any, 0, len(changes))
	for _, change := range changes {
		details = append(details, map[string]any{
			"field": change.Field,
			"from":  change.From,
			"to":    change.To,
		})
	}

	return details
}

func stringPointerValue(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func intPointerValue(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func sameOptionalString(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func sameOptionalInt(left, right *int) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func sameStringSlice(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}

	return true
}
