//go:build fid_epic_rehearsal

package main

import (
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// Exercise malformed inputs with all prerequisites satisfied for the stream,
// so only the input validation can prevent the receipt from being written.
func refuseMalformedLandingReview(stream string, refuse func(reviewrecord.Input, string)) {
	type invalidInput struct {
		name   string
		want   string
		change func(*reviewrecord.Input)
	}
	cases := []invalidInput{
		{"empty-session", "session ID", func(in *reviewrecord.Input) { in.Reviewer.SessionID = "" }},
		{"invalid-session", "session ID", func(in *reviewrecord.Input) { in.Reviewer.SessionID = "invalid session" }},
		{"invalid-actor", "work actor", func(in *reviewrecord.Input) { in.Reviewer.Actor = "invalid" }},
		{"service-actor", "work actor", func(in *reviewrecord.Input) { in.Reviewer.Actor = "service:reviewer" }},
		{"invalid-model", "reviewer model", func(in *reviewrecord.Input) { in.Reviewer.Model = "invalid" }},
		{"invalid-effort", "reviewer effort", func(in *reviewrecord.Input) { in.Reviewer.Effort = "invalid effort" }},
		{"missing-findings", "profiles, findings, purpose and verification", func(in *reviewrecord.Input) { in.Findings = nil }},
		{"missing-purpose", "purpose and verification", func(in *reviewrecord.Input) { in.Purpose = " " }},
		{"missing-verification", "purpose and verification", func(in *reviewrecord.Input) { in.Verification = " " }},
	}
	major := reviewrecord.FindingInput{Profile: "code", Severity: "major", Summary: "Whole-epic defect", Evidence: "Combined changes disagree", Fix: "Resolve the conflict"}
	disposition := reviewrecord.Disposition{FindingID: "RND-task-1", Disposition: "resolved", Reason: "Reviewed the fix"}
	if stream == epicreview.Judge {
		judgeFinding := major
		judgeFinding.Profile = "merge"
		cases = append(cases,
			invalidInput{"invalid-verdict", "MERGE or HOLD", func(in *reviewrecord.Input) { in.Verdict = "APPROVE" }},
			invalidInput{"invalid-profile", "merge profile", func(in *reviewrecord.Input) { in.Profiles = []string{"code"} }},
			invalidInput{"missing-reason", "reason", func(in *reviewrecord.Input) { in.Reason = " " }},
			invalidInput{"judge-with-finding", "no findings or dispositions", func(in *reviewrecord.Input) { in.Findings = []reviewrecord.FindingInput{judgeFinding} }},
			invalidInput{"judge-with-disposition", "no findings or dispositions", func(in *reviewrecord.Input) { in.Dispositions = []reviewrecord.Disposition{disposition} }},
			invalidInput{"judge-lane-raise", "cannot dispose of task findings or raise its lane", func(in *reviewrecord.Input) {
				in.LaneRaise = &reviewrecord.LaneRaise{Lane: "assured", Reason: "Risk discovered"}
			}},
		)
	} else {
		cases = append(cases,
			invalidInput{"invalid-verdict", "APPROVE or CHANGES", func(in *reviewrecord.Input) { in.Verdict = "MERGE" }},
			invalidInput{"judge-only-reason", "judge fields require judge stream", func(in *reviewrecord.Input) { in.Reason = "Judge reason" }},
			invalidInput{"no-code-profile", "code profile", func(in *reviewrecord.Input) { in.Profiles = []string{"test-adequacy"} }},
			invalidInput{"missing-profiles", "profiles, findings, purpose and verification", func(in *reviewrecord.Input) { in.Profiles = nil }},
			invalidInput{"duplicate-profile", "duplicate review profile", func(in *reviewrecord.Input) { in.Profiles = []string{"code", "code"} }},
			invalidInput{"changes-without-major", "major findings", func(in *reviewrecord.Input) { in.Verdict = "CHANGES" }},
			invalidInput{"approve-with-major", "major findings", func(in *reviewrecord.Input) { in.Findings = []reviewrecord.FindingInput{major} }},
			invalidInput{"finding-without-evidence", "summary, evidence and fix", func(in *reviewrecord.Input) {
				in.Verdict = "CHANGES"
				finding := major
				finding.Evidence = ""
				in.Findings = []reviewrecord.FindingInput{finding}
			}},
			invalidInput{"invalid-finding-location", "positive line", func(in *reviewrecord.Input) {
				in.Verdict = "CHANGES"
				finding := major
				finding.Location = &reviewrecord.Location{File: "work.go", Line: 0}
				in.Findings = []reviewrecord.FindingInput{finding}
			}},
			invalidInput{"task-disposition", "cannot dispose of task findings or raise its lane", func(in *reviewrecord.Input) { in.Dispositions = []reviewrecord.Disposition{disposition} }},
		)
	}
	for _, tc := range cases {
		input := landingReviewInput(stream, "agent:fresh", "invalid-"+stream+"-"+tc.name)
		tc.change(&input)
		refuse(input, tc.want)
	}
}
