package reviewrecord

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	_ "modernc.org/sqlite"
)

func TestJudgeCurrencyAcrossResumedUpdate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change string
		want   bool
	}{
		{"linked resume", "", true},
		{"current hold belongs to another task", "UPDATE holds SET task_id='FID-other' WHERE id='resumed'", false},
		{"intermediate hold belongs to another task", "UPDATE holds SET task_id='FID-other' WHERE id='updating'", false},
		{"original hold belongs to another task", "UPDATE holds SET task_id='FID-other' WHERE id='original'", false},
		{"ordinary handoff interrupts inheritance", `INSERT INTO handoffs VALUES('HOF-middle','FID-task','updating','{"id":"HOF-middle","task_id":"FID-task","hold_id":"updating"}')`, false},
		{"missing receipt", "DELETE FROM default_conflicts", false},
		{"changed receipt fingerprint", `UPDATE default_conflicts SET record_json=json_set(record_json,'$.binding.fingerprint','edited')`, false},
		{"changed receipt algorithm", `UPDATE default_conflicts SET record_json=json_set(record_json,'$.binding.algorithm','different')`, false},
		{"conflict receipt", `UPDATE default_conflicts SET record_json=json_set(record_json,'$.cause','default-conflict')`, false},
		{"mismatched receipt handoff", `UPDATE default_conflicts SET record_json=json_set(record_json,'$.handoff_id','HOF-other')`, false},
		{"broken replacement", "UPDATE holds SET replaces_hold_id='missing' WHERE id='updating'", false},
		{"replacement cycle", "UPDATE holds SET replaces_hold_id='updating' WHERE id='updating'", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			conn, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })
			conn.SetMaxOpenConns(1)
			_, err = conn.Exec(`CREATE TABLE holds(id TEXT PRIMARY KEY, task_id TEXT, replaces_hold_id TEXT);
CREATE TABLE handoffs(id TEXT PRIMARY KEY, task_id TEXT, hold_id TEXT, record_json TEXT);
CREATE TABLE default_conflicts(hold_id TEXT, task_id TEXT, record_json TEXT);
CREATE TABLE merge_calls(handoff_id TEXT,verdict TEXT,actor TEXT,reason TEXT,source_id TEXT,at TEXT);
INSERT INTO merge_calls VALUES('HOF-current','HOLD','human:mark','Inspect update','call','2026-12-21T00:00:00Z');
INSERT INTO holds VALUES('original','FID-task',NULL),('updating','FID-task','original'),('resumed','FID-task','updating');`)
			if err != nil {
				t.Fatal(err)
			}
			fp := Binding{Algorithm: "algorithm", Fingerprint: "unchanged"}
			r := Round{TaskID: "FID-task", HandoffID: "HOF-original", Binding: fp, Stream: "judge", Verdict: "MERGE"}
			original := handoffrecord.Record{View: handoffrecord.View{ID: r.HandoffID}, TaskID: r.TaskID, HoldID: "original"}
			h := handoffrecord.Record{View: handoffrecord.View{ID: "HOF-current"}, TaskID: r.TaskID, HoldID: "resumed"}
			for _, handoff := range []handoffrecord.Record{original, h} {
				raw, err := json.Marshal(handoff)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := conn.Exec(`INSERT INTO handoffs VALUES(?,?,?,?)`, handoff.ID, handoff.TaskID, handoff.HoldID, string(raw)); err != nil {
					t.Fatal(err)
				}
			}
			receipt := defaultconflict.Record{Evidence: defaultconflict.Evidence{Cause: "default-behind", HandoffID: original.ID}}
			receipt.Binding.Algorithm, receipt.Binding.Fingerprint = fp.Algorithm, fp.Fingerprint
			raw, err := json.Marshal(receipt)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Exec(`INSERT INTO default_conflicts VALUES(?,?,?)`, original.HoldID, original.TaskID, string(raw)); err != nil {
				t.Fatal(err)
			}
			if tc.change != "" {
				if _, err := conn.Exec(tc.change); err != nil {
					t.Fatal(err)
				}
			}
			current, err := JudgeCurrent(conn, r, h, fp)
			if err != nil || current != tc.want {
				t.Fatalf("judge currency=%t, %v; want %t", current, err, tc.want)
			}
			view, err := VisibleRound(conn, r)
			if err != nil || view.Sealed == tc.want {
				t.Fatalf("judge reveal=%+v, %v; want revealed=%t", view, err, tc.want)
			}
			if tc.want && (view.PersonCall == nil || view.PersonCall.HandoffID != h.ID || view.Agrees == nil || *view.Agrees) {
				t.Fatalf("inherited call lost its comparison: %+v", view)
			}
		})
	}
}
