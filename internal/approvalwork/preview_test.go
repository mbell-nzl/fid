package approvalwork

import (
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/approvalrecord"
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func TestApprovalPreviewBox(t *testing.T) {
	t.Parallel()
	for _, populated := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty evidence", true: "full evidence"}[populated], func(t *testing.T) {
			t.Parallel()
			path := "docs/a directory with spaces/a long approval evidence filename.md"
			p := Preview{TaskID: "FID-123abc", Handoff: handoffrecord.Record{View: handoffrecord.View{ID: "HOF-123abc", Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40)}, Lane: "assured"}, Fingerprint: fingerprint.Result{Algorithm: "patch-id-verbatim-per-file-v1", Fingerprint: strings.Repeat("c", 64)}, Diffstat: " " + path + " | 1 +\n 1 file changed, 1 insertion(+)\n", NoOtherModel: true}
			want := []string{"FID-123abc", "Assured", "HOF-123abc", p.Handoff.Base, p.Handoff.Head, p.Fingerprint.Algorithm, p.Fingerprint.Fingerprint, path, "1 file changed, 1 insertion(+)", "no other-model review", "Approval records your decision; done still requires every gate."}
			if populated {
				p.Checks = []string{"unit: passed · counts=true · CHK-123abc"}
				p.Streams = map[string]string{"primary": "APPROVE · agent:reviewer · model/example · current · RND-123abc"}
				p.Majors = []reviewrecord.Finding{{ID: "FND-123abc", FindingInput: reviewrecord.FindingInput{Summary: strings.Repeat("Long major evidence ", 10) + "\x1b[31m"}}}
				p.Earlier = []approvalrecord.Record{{ID: "PDN-123abc", Actor: "human:mark", At: "2026-12-17T12:00:00Z", Reason: strings.Repeat("Long approval reason ", 10)}, {ID: "PDN-456def", Binding: approvalrecord.Binding{Algorithm: p.Fingerprint.Algorithm, Fingerprint: p.Fingerprint.Fingerprint}}}
				want = append(want, p.Checks[0], "primary: "+p.Streams["primary"], "separate: missing", "FND-123abc", "\\u001b[31m", "PDN-123abc", "human:mark", "stale", "current", "Long approval reason")
				want = append(want, cli.EscapeControlText(p.Majors[0].Summary), strings.TrimSpace(p.Earlier[0].Reason))
			} else {
				want = append(want, "○ No checks required", "primary: missing", "separate: missing", "○ No open majors", "○ No earlier approvals")
			}
			var out strings.Builder
			if err := WritePrompt(&out, p); err != nil {
				t.Fatal(err)
			}
			got := out.String()
			if !strings.HasPrefix(got, "╭") || !strings.HasSuffix(got, display.BottomBorder(72)+"\nType FID-123abc to approve: ") || strings.ContainsRune(got, '\x1b') {
				t.Fatalf("unboxed, coloured or misplaced prompt: %q", got)
			}
			flat := strings.Join(strings.Fields(got), " ")
			if !strings.Contains(got, path) {
				t.Errorf("diffstat path split across lines: %s", got)
			}
			for _, value := range want {
				if !strings.Contains(flat, value) {
					t.Errorf("preview lost %q: %s", value, got)
				}
			}
			for _, line := range strings.Split(got, "\n") {
				if display.VisibleWidth(line) > 72 {
					t.Errorf("line exceeds width: %q", line)
				}
			}
		})
	}
}

func TestApprovalPreviewLocalTimesAndLongID(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.December, 18, 2, 0, 0, 0, time.FixedZone("NZDT", 13*60*60))
	p := Preview{TaskID: strings.Repeat("X", 90), Earlier: []approvalrecord.Record{
		{ID: "PDN-123abc", At: "2026-12-17T12:00:00Z"},
		{ID: "PDN-456def", At: "2026-12-16T12:00:00Z"},
	}}
	var out strings.Builder
	if err := WritePromptWithDisplay(&out, p, display.Renderer{}, now, 53); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{p.TaskID, "01:00", "2026-12-17 01:00", "Type " + p.TaskID + " to approve: "} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("preview lost %q: %s", want, out.String())
		}
	}
}
