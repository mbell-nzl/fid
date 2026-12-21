package export

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
)

func TestHandoffJudgeBindingAdmissionEveryPath(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"live", "replay", "import"} {
		for _, tc := range []struct {
			name   string
			change func(*fingerprint.Result)
			omit   bool
			valid  bool
		}{
			{name: "observed comparison without git objects", valid: true},
			{name: "historical absence", omit: true, valid: true},
			{name: "unknown algorithm", change: func(b *fingerprint.Result) { b.Algorithm = "unknown" }},
			{name: "missing fingerprint", change: func(b *fingerprint.Result) { b.Fingerprint = "" }},
			{name: "malformed fingerprint", change: func(b *fingerprint.Result) { b.Fingerprint = strings.Repeat("g", 64) }},
			{name: "different base", change: func(b *fingerprint.Result) { b.Base = strings.Repeat("d", 40) }},
			{name: "different head", change: func(b *fingerprint.Result) { b.Head = strings.Repeat("d", 40) }},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				v, event := handoffArchiveFixture(t)
				var h handoffrecord.Record
				if err := json.Unmarshal([]byte(event.Effects[0].Values["record_json"].(string)), &h); err != nil {
					t.Fatal(err)
				}
				if !tc.omit {
					h.JudgeBinding = &fingerprint.Result{Algorithm: fingerprint.Algorithm, Fingerprint: strings.Repeat("f", 64), Base: h.Base, Head: h.Head}
					if tc.change != nil {
						tc.change(h.JudgeBinding)
					}
				}
				event.Effects[0].Values["record_json"] = encodedLean(h)
				before := handoffProjectionSnapshot(t, v)
				err := applyReworkEvent(v, mode, event)
				if (err == nil) != tc.valid {
					t.Fatalf("admission=%v, want valid=%t", err, tc.valid)
				}
				if (!tc.valid || mode == "live") && handoffProjectionSnapshot(t, v) != before {
					t.Fatal("rejected binding or live admission dry run changed the projection")
				}
				if tc.valid && mode != "live" {
					var raw string
					if err := v.conn.QueryRow(`SELECT record_json FROM handoffs WHERE id=?`, h.ID).Scan(&raw); err != nil || raw != encodedLean(h) {
						t.Fatalf("hand-off lost observed judge binding: %s %v", raw, err)
					}
				}
			})
		}
	}
}
