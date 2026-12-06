package projectioncmp_test

import (
	"path/filepath"
	"testing"

	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/projectioncmp"
)

func TestSnapshotsPreserveSQLiteValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, declaration, before, after string
		equal                            bool
	}{
		{name: "unchanged null", before: `NULL`, after: `NULL`, equal: true},
		{name: "unchanged integer", before: `9223372036854775807`, after: `9223372036854775807`, equal: true},
		{name: "unchanged real", before: `1.0000000000000002`, after: `1.0000000000000002`, equal: true},
		{name: "unchanged text", before: `'task'`, after: `'task'`, equal: true},
		{name: "unchanged blob", before: `x'0102'`, after: `x'0102'`, equal: true},
		{name: "unchanged empty blob", before: `x''`, after: `x''`, equal: true},
		{name: "unchanged invalid UTF-8", before: `CAST(x'80' AS TEXT)`, after: `CAST(x'80' AS TEXT)`, equal: true},
		{name: "unchanged infinity", before: `1e999`, after: `1e999`, equal: true},
		{name: "null and empty blob", before: `NULL`, after: `x''`},
		{name: "empty text and empty blob", before: `''`, after: `x''`},
		{name: "integer and real", before: `1`, after: `1.0`},
		{name: "integer and text", before: `1`, after: `'1'`},
		{name: "real and text", before: `1.0`, after: `'1'`},
		{name: "text and blob collision", before: `'task'`, after: `x'b5ab24'`},
		{name: "blob and text collision", before: `x'0102'`, after: `'AQI='`},
		{name: "text and blob same bytes", before: `'task'`, after: `x'7461736b'`},
		{name: "large integers", before: `9007199254740992`, after: `9007199254740993`},
		{name: "real precision", before: `1.0000000000000002`, after: `1.0000000000000004`},
		{name: "subnormal reals", before: `5e-324`, after: `1e-323`},
		{name: "infinities", before: `1e999`, after: `-1e999`},
		{name: "text bytes", before: `CAST(x'80' AS TEXT)`, after: `CAST(x'81' AS TEXT)`},
		{name: "embedded null text", before: `'a'||char(0)||'b'`, after: `'a'||char(0)||'c'`},
		{name: "blob bytes", before: `x'0001'`, after: `x'0002'`},
		{name: "datetime text", declaration: "DATETIME", before: `'2026-01-01 00:00:00Z'`, after: `'2026-01-01T00:00:00Z'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			conn, err := fiddb.Open(filepath.Join(t.TempDir(), "projection.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := conn.Close(); err != nil {
					t.Error(err)
				}
			})
			if _, err := conn.Exec(`CREATE TABLE canonical (id INTEGER PRIMARY KEY, value ` + tc.declaration + `)`); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Exec(`INSERT INTO canonical VALUES (1,` + tc.before + `)`); err != nil {
				t.Fatal(err)
			}
			before, err := projectioncmp.Read(conn)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Exec(`UPDATE canonical SET value=` + tc.after); err != nil {
				t.Fatal(err)
			}
			after, err := projectioncmp.Read(conn)
			if err != nil {
				t.Fatal(err)
			}
			if err := projectioncmp.Compare(before, after); (err == nil) != tc.equal {
				t.Fatalf("compare %s to %s = %v, want equal=%t", tc.before, tc.after, err, tc.equal)
			}
		})
	}
}
