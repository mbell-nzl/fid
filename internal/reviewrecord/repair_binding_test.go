package reviewrecord_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	_ "modernc.org/sqlite"
)

func TestRepairReviewBindingIsScopedAndExact(t *testing.T) {
	t.Parallel()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Exec(`CREATE TABLE epic_run_repairs(id TEXT PRIMARY KEY, record_json TEXT)`); err != nil {
		t.Fatal(err)
	}
	base, pin, head := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	repair := epicrun.Repair{Update: epicrun.Update{RepairID: "FID-repair", Base: base, Main: policy.Source{Ref: "origin/main", Commit: pin}, Conflicts: []string{"conflict.go"}}}
	for _, r := range []epicrun.Repair{repair, {Update: epicrun.Update{RepairID: "FID-clean", Base: base, Main: repair.Main, Conflicts: []string{}}}} {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(`INSERT INTO epic_run_repairs VALUES (?, ?)`, r.RepairID, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	const algorithm = "epic-repair-commits-v1"
	digest := func(base, pin, head string) string {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(algorithm+"\n"+base+"\n"+pin+"\n"+head+"\n")))
	}
	good := fingerprint.Result{Algorithm: algorithm, Fingerprint: digest(base, pin, head), Base: base, Head: head}
	for _, task := range []string{repair.RepairID, "FID-clean"} {
		if err := reviewrecord.ValidateReviewFingerprint(conn, task, good); err != nil {
			t.Errorf("valid repair binding refused for %s: %v", task, err)
		}
		for _, wrong := range []fingerprint.Result{
			{Algorithm: algorithm, Fingerprint: digest(base, base, head), Base: base, Head: head},
			{Algorithm: algorithm, Fingerprint: good.Fingerprint, Base: base, Head: strings.Repeat("d", 40)},
			{Algorithm: algorithm, Fingerprint: good.Fingerprint, Base: strings.Repeat("d", 40), Head: head},
			{Algorithm: algorithm, Fingerprint: digest(base, pin, base), Base: base, Head: base},
		} {
			if err := reviewrecord.ValidateReviewFingerprint(conn, task, wrong); err == nil {
				t.Errorf("invalid exact repair binding accepted for %s: %+v", task, wrong)
			}
		}
	}
	if err := reviewrecord.ValidateReviewFingerprint(conn, "FID-ordinary", good); err == nil {
		t.Error("exact repair binding accepted for an ordinary task")
	}
}
