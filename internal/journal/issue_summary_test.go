package journal

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestReplayRefusesMalformedIssueSummary(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		value any
		rule  string
	}{
		{"non-text", 123, "invalid column or scalar summary"},
		{"untrimmed", "  Explanation. ", "summary must be trimmed"},
		{"blank", "", "summary is required"},
		{"multiline", "First line\nSecond line", "control character"},
		{"too long", strings.Repeat("界", 501), "500 characters"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			event := admissionIssueCreated()
			event.Effects[0].Values["summary"] = test.value
			mode := "replay"
			workspace := newAdmissionWorkspace(t, admissionPrefix(), mode)
			before := projectedAdmissionPrefix(t, workspace, event)
			err := workspace.admit(t, mode, event)
			var refused *RowIdentityError
			if !errors.As(err, &refused) || refused.Table != "issues" || !strings.Contains(refused.Reason, test.rule) {
				t.Fatalf("replay = %v, want an issues row refusal naming %q", err, test.rule)
			}
			if !reflect.DeepEqual(before, stateProjection(t, workspace.root)) {
				t.Fatal("refused replay changed the projected prefix")
			}
		})
	}
}
