package reviewrecord

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
)

func TestConsecutiveBehindUpdates(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, change string
		want         int64
	}{
		{"three completed updates", "", 3},
		{"conflict breaks chain", `UPDATE default_conflicts SET record_json=json_set(record_json,'$.cause','default-conflict') WHERE hold_id='hold1'`, 1},
		{"ordinary handoff breaks chain", `DELETE FROM default_conflicts WHERE hold_id='hold1'`, 1},
		{"edited update resets chain", `UPDATE default_conflicts SET record_json=json_set(record_json,'$.binding.Fingerprint','edited') WHERE hold_id='hold2'`, 0},
		{"edited middle handoff resets chain", `UPDATE handoffs SET record_json=json_set(record_json,'$.judge_binding.Fingerprint','edited') WHERE hold_id='hold2'`, 1},
		{"other task does not count", `UPDATE holds SET task_id='FID-other' WHERE id='hold2'`, 0},
		{"resumed hold preserves count", `INSERT INTO holds VALUES('resumed','FID-task','hold2'); UPDATE holds SET replaces_hold_id='resumed' WHERE id='hold3'`, 3},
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
CREATE TABLE default_conflicts(hold_id TEXT, task_id TEXT, record_json TEXT);`)
			if err != nil {
				t.Fatal(err)
			}
			var current handoffrecord.Record
			fp := Binding{Algorithm: "algorithm", Fingerprint: "same"}
			for i := range 4 {
				hold := fmt.Sprintf("hold%d", i)
				previous := fmt.Sprintf("hold%d", i-1)
				current = handoffrecord.Record{View: handoffrecord.View{ID: fmt.Sprintf("HOF-%d", i)}, TaskID: "FID-task", HoldID: hold, JudgeBinding: &fingerprint.Result{Algorithm: fp.Algorithm, Fingerprint: fp.Fingerprint}}
				raw, err := json.Marshal(current)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := conn.Exec(`INSERT INTO holds VALUES(?,?,?)`, hold, "FID-task", previous); err != nil {
					t.Fatal(err)
				}
				if _, err := conn.Exec(`INSERT INTO handoffs VALUES(?,?,?,?)`, current.ID, current.TaskID, hold, string(raw)); err != nil {
					t.Fatal(err)
				}
				if i == 3 {
					continue
				}
				r := defaultconflict.Record{Evidence: defaultconflict.Evidence{Cause: "default-behind", HandoffID: current.ID}, Binding: fingerprint.Result{Algorithm: fp.Algorithm, Fingerprint: fp.Fingerprint}}
				raw, err = json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := conn.Exec(`INSERT INTO default_conflicts VALUES(?,?,?)`, hold, current.TaskID, string(raw)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.change != "" {
				if _, err := conn.Exec(tc.change); err != nil {
					t.Fatal(err)
				}
			}
			got, err := BehindUpdateCount(conn, current, fp)
			if err != nil || got != tc.want {
				t.Fatalf("count=%d err=%v want=%d", got, err, tc.want)
			}
		})
	}
}
