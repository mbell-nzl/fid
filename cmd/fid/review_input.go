package main

import (
	"reflect"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func reviewText(name, requirement, meaning, placeholder string) cli.InputField {
	return cli.InputField{Name: name, Type: "string", Requirement: requirement, Meaning: meaning, Placeholder: placeholder}
}

func reviewDescriptor() cli.InputDescriptor {
	profile := reviewText("profile", "required", "Name the profile that raised the finding.", "code")
	severity := reviewText("severity", "required", "A major finding blocks; a minor finding requires an answer; a nit is optional.", "major")
	severity.Members = []string{"major", "minor", "nit"}
	stream := reviewText("stream", "required", "Select the primary review, separate Assured review, or shadow merge judge.", "primary")
	stream.Members = []string{"primary", "separate", "judge"}
	verdict := reviewText("verdict", "required", "Reviews use CHANGES exactly when a major remains open; the judge uses MERGE or HOLD.", "APPROVE")
	verdict.Members = []string{"APPROVE", "CHANGES", "MERGE", "HOLD"}
	line := int64(1)
	return cli.InputDescriptor{Operation: "review.record", Purpose: "Record one attributed review session with every required profile.", Type: reflect.TypeFor[reviewrecord.Input](), Fields: []cli.InputField{
		{Name: "reviewer", Type: "object", Requirement: "required", Meaning: "Attribute the review independently of the recorder.", Children: []cli.InputField{
			reviewText("actor", "required", "Identify the reviewer with a typed actor.", "agent:reviewer"), reviewText("model", "optional", "Identify the model as <family>/<model>; omitted means unknown.", "claude/opus-5.5"), reviewText("effort", "optional", "State the reviewer's declared effort.", "high"), reviewText("session_id", "required", "Identify the attributed fresh session.", "review-session-1"),
		}}, stream,
		reviewText("reason", "optional", "Give a reason for the shadow judge call; this is required for the judge.", "The receipts support merging."),
		{Name: "lane_raise", Type: "object", Requirement: "optional", Meaning: "Recommend a higher lane without applying it.", Children: []cli.InputField{reviewText("lane", "required", "Name the higher lane.", "assured"), reviewText("reason", "required", "Explain why the lane should be raised.", "Trust boundary changed.")}},
		{Name: "profiles", Type: "array", Requirement: "required", Meaning: "List every profile this session reviewed.", Element: &cli.InputField{Type: "string", Placeholder: "code"}}, verdict,
		reviewText("purpose", "required", "Describe what the change sets out to do, as the review read it.", "Persist confirmed merges and completed CI attempts."),
		{Name: "findings", Type: "array", Requirement: "required", Meaning: "List the findings; use [] for none. fid assigns IDs.", Element: &cli.InputField{Type: "object", Children: []cli.InputField{profile, severity, reviewText("summary", "required", "Describe the problem found.", "Conflicting merge retries have no regression coverage."), {Name: "location", Type: "object", Requirement: "nullable", Meaning: "Give a file and positive line number, or null.", Children: []cli.InputField{reviewText("file", "required", "Name the file relative to the repository.", "cmd/fid/merge_records_test.go"), {Name: "line", Type: "integer", Requirement: "required", Meaning: "Give the positive line number.", MinInt: &line}}}, reviewText("evidence", "required", "Give evidence supporting the finding.", "Disabling the conflict guard left the focused tests green."), reviewText("fix", "required", "Describe the requested action.", "Retry the same key with changed task and PR; assert refusal and unchanged state.")}}},
		{Name: "dispositions", Type: "array", Requirement: "optional", Meaning: "List earlier findings assessed by this session; omitted means none.", Element: &cli.InputField{Type: "object", Children: []cli.InputField{
			reviewText("finding_id", "required", "Identify an earlier finding of this task.", "RND-a1b2c3-1"),
			{Name: "disposition", Type: "string", Requirement: "required", Meaning: "Use resolved or not-applicable to close the finding; open leaves it open.", Placeholder: "resolved", Members: []string{"resolved", "not-applicable", "open"}},
			reviewText("reason", "required", "Give evidence for this disposition.", "The new regression passes and catches the original fault."),
		}}},
		reviewText("verification", "required", "Describe the commands, results, probes and limitations.", "Focused tests passed; conflict-guard probe was not caught."),
		{Name: "provenance", Type: "object", Requirement: "optional", Meaning: "Supply the original review prompt, command and raw output.", Children: []cli.InputField{reviewText("prompt", "optional", "Give the launch prompt.", "Review PR 79 with code and test-adequacy."), reviewText("command", "optional", "Give the launch command.", "codex review"), reviewText("output", "optional", "Supply the unchanged reviewer output.", "## Review: CHANGES")}},
	}}
}
