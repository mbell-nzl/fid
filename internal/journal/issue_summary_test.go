package journal

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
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

func TestLegacyIssueReplayRejectsSummaryWrites(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"replay", "rebuild"} {
		for _, test := range []struct{ name, summary string }{
			{"historical row", ""},
			{"summary from a newer schema", "Explanation."},
			{"malformed summary", "First line\nSecond line"},
		} {
			t.Run(mode+"/"+test.name, func(t *testing.T) {
				t.Parallel()
				event := admissionIssueCreated()
				event.EventSchema = EventSchemaV1
				event.Actor = Actor{Role: "developer"}
				event.Command = Command{Argv: []string{"fid", "issue", "create"}, CWD: ".", FIDVersion: "0.1.0"}
				delete(event.Effects[0].Values, "lane")
				if test.summary != "" {
					event.Effects[0].Values["summary"] = test.summary
				}
				workspace := newAdmissionWorkspace(t, admissionPrefix(), mode)
				err := workspace.admit(t, mode, event)
				conn := openReplayDB(t, config.WorkspacePathsForRoot(workspace.root).DatabasePath)
				defer closeProjectDB(t, conn)
				var summary sql.NullString
				readErr := conn.QueryRow(`SELECT summary FROM issues WHERE id='FID-c'`).Scan(&summary)
				if test.summary == "" {
					if err != nil || readErr != nil || summary.Valid {
						t.Fatalf("historical row: admission=%v, summary=%+v, read=%v", err, summary, readErr)
					}
					return
				}
				var refused *RowIdentityError
				if !errors.As(err, &refused) || refused.Table != "issues" || !strings.Contains(refused.Reason, "summary requires Event-v2") || !errors.Is(readErr, sql.ErrNoRows) {
					t.Fatalf("legacy summary: admission=%v, summary=%+v, read=%v, want refusal and no row", err, summary, readErr)
				}
			})
		}
	}
}

func TestReplayBindsIssueCreateReceiptSummaryToRow(t *testing.T) {
	t.Parallel()
	const original = "Original explanation."
	for _, test := range []struct {
		name, rowSummary, receipt, rule string
	}{
		{"historical", "", `{"kind":"task"}`, ""},
		{"matching", original, `{"kind":"task","summary":"Original explanation."}`, ""},
		{"multiline", original, `{"kind":"task","summary":"First\nSecond"}`, "control character"},
		{"different", original, `{"kind":"task","summary":"Another explanation."}`, "does not match"},
		{"missing", original, `{"kind":"task"}`, "does not match"},
		{"invented", "", `{"kind":"task","summary":"Another explanation."}`, "does not match"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			event := admissionIssueCreated()
			if test.rowSummary != "" {
				event.Effects[0].Values["summary"] = test.rowSummary
			}
			request := IdempotencyRequest{OperationScope: "issue.create:project-1", IdempotencyKey: "create-c", RequestDigest: "sha256:" + strings.Repeat("c", 64)}
			event.Idempotency = &EventIdempotency{Key: request.IdempotencyKey, Scope: request.OperationScope, RequestDigest: request.RequestDigest}
			event.Effects = append(event.Effects, idempotencyResultEffect(request, event, "FID-c", `{"issue":`+test.receipt+`,"replayed":false}`))
			workspace := newAdmissionWorkspace(t, admissionPrefix(), "rebuild")
			before := stateProjection(t, workspace.root)
			err := workspace.admit(t, "rebuild", event)
			if test.rule == "" {
				if err != nil {
					t.Fatalf("valid creation refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "summary") || !strings.Contains(err.Error(), test.rule) {
				t.Fatalf("rebuild = %v, want summary refusal naming %q", err, test.rule)
			}
			if !reflect.DeepEqual(before, stateProjection(t, workspace.root)) {
				t.Fatal("refused receipt changed the projected prefix")
			}
		})
	}
}
