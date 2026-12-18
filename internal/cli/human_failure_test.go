package cli

import (
	"strconv"
	"strings"
	"testing"
)

func TestHumanFailureLines(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name                  string
		code                  Code
		details               map[string]any
		operation, leaf, want string
	}{
		{"scalars", CodeStateConflict, map[string]any{"z": true, "a": []any{"one", 2}, "nested": map[string]any{"ignored": true}, "null": nil}, "issue.update", "fid issue update", "reason: state-conflict; a=one,2, null=null, z=true"},
		{"authority", CodeAuthorityDenied, map[string]any{"actor_id": "agent:builder", "operation": "task.takeover", "required_actions": []string{"task.takeover"}, "required_capabilities": []string{"task.takeover"}}, "task.takeover", "fid takeover", "reason: authority-denied; actor_id=agent:builder"},
		{"authority without actor", CodeAuthorityDenied, map[string]any{"actor_id": nil, "operation": "task.takeover", "required_actions": []string{"task.takeover"}, "required_capabilities": []string{"task.takeover"}}, "task.takeover", "fid takeover", "reason: authority-denied; actor_id=null"},

		{"conflict", CodeIdempotencyConflict, map[string]any{"differing_fields": []string{"--actor", "source"}}, "artifact.verify", "fid artifact verify", "reason: idempotency-conflict; differing fields: --actor,source\nnext: resend the original input, or use a new --idempotency-key"},
		{"transition", CodeTransitionNotPermitted, map[string]any{"unsatisfied": []string{"first", "second"}}, "issue.transition", "fid issue transition", "reason: transition-not-permitted; first,second"},

		{"input", CodeInvalidArgument, map[string]any{"argument": "input.a", "allowed": []string{"a", "b"}, "value": "ignored"}, "artifact.verify", "fid artifact verify", "reason: invalid-argument; argument=input.a, allowed=a|b\nnext: see fid artifact verify --help; template: fid artifact verify --example"},
		{"no input", CodeInvalidArgument, map[string]any{"argument": "--title", "allowed": []string{"string"}}, "issue.create", "fid issue create", "reason: invalid-argument; argument=--title, allowed=string"},
		{"generic create", CodeInvalidArgument, map[string]any{"argument": "request", "allowed": []string{"accepted issue.create input"}}, "issue.create", "fid issue create", "reason: invalid-argument; argument=request, allowed=accepted fid issue create input"},
		{"generic update", CodeInvalidArgument, map[string]any{"argument": "request", "allowed": []any{"accepted issue.update input", "string"}}, "issue.update", "fid issue update", "reason: invalid-argument; argument=request, allowed=accepted fid issue update input|string"},

		{"controls", CodeIssueNotFound, map[string]any{"id": "ISS-\n\r\t\x1b"}, "issue.get", "fid issue get", `reason: issue-not-found; id=ISS-\n\r\t\u001b`},
		{"format path", CodeProjectNotFound, map[string]any{"path": "/tmp/\u202e\U000e0001"}, "issue.get", "fid issue get", `reason: project-not-found; path=/tmp/\u202e\U000e0001`},
		{"show not found", CodeIssueNotFound, map[string]any{"id": "FID-nope"}, "issue.show", "fid show", "reason: issue-not-found; id=FID-nope\nnext: fid issue list"},
		{"get not found", CodeIssueNotFound, map[string]any{"id": "FID-nope"}, "issue.get", "fid issue get", "reason: issue-not-found; id=FID-nope"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			parts := HumanFailureParts(row.operation, row.leaf, Failure{Code: row.code, Message: `escaped\nmessage`, Details: row.details}, row.name == "input")
			if parts.Summary != `escaped\nmessage` {
				t.Fatalf("summary = %q", parts.Summary)
			}
			text := parts.Reason
			if parts.Next != "" {
				text += "\nnext: " + parts.Next
			}
			if text != row.want {
				t.Fatalf("got %q want %q", text, row.want)
			}
		})
	}
}

func TestHumanFailureReasonCut(t *testing.T) {
	t.Parallel()
	prefix := "reason: issue-not-found; id="
	for _, size := range []int{200, 201} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			t.Parallel()
			value := strings.Repeat("é", size-len(prefix))
			parts := HumanFailureParts("issue.get", "fid issue get", Failure{Code: CodeIssueNotFound, Message: "missing", Details: map[string]any{"id": value}}, false)
			want := prefix + value
			if size > 200 {
				want = string([]rune(want)[:200]) + "…"
			}
			if parts.Reason != want || parts.Summary != "missing" || parts.Next != "" {
				t.Fatalf("got %#v want reason %q, summary missing and no next step", parts, want)
			}
		})
	}
	value := strings.Repeat("a", 199-len(prefix)) + "\x1b"
	parts := HumanFailureParts("issue.get", "fid issue get", Failure{Code: CodeIssueNotFound, Message: "missing", Details: map[string]any{"id": value}}, false)
	if want := prefix + strings.Repeat("a", 199-len(prefix)) + "…"; parts.Reason != want {
		t.Fatalf("split escape: %q want %q", parts.Reason, want)
	}
}
