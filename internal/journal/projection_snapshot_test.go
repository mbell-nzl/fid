package journal

// Snapshot every projected table for generic atomicity and rebuild assertions.
import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/projectioncmp"
)

func currentProjectionSnapshot(t *testing.T, conn *sql.DB) map[string][]string {
	t.Helper()
	if err := projectioncmp.ValidateLocal(conn, time.Unix(0, 1), projectioncmp.CurrentBuild(), false); err != nil {
		t.Fatal(err)
	}
	snapshot, err := projectioncmp.Read(conn)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func dumpProjectionQuery(t *testing.T, conn *sql.DB, name, query string) string {
	t.Helper()

	rows, err := conn.Query(query)
	if err != nil {
		t.Fatalf("query %s: %v", name, err)
	}
	defer closeProjectDB(t, rows)

	columns, err := rows.Columns()
	if err != nil {
		t.Fatalf("columns %s: %v", name, err)
	}

	var result []string
	for rows.Next() {
		values := make([]any, len(columns))
		destinations := make([]any, len(columns))
		for index := range destinations {
			destinations[index] = &values[index]
		}
		if err := rows.Scan(destinations...); err != nil {
			t.Fatalf("scan %s: %v", name, err)
		}

		row := make([]string, len(values))
		for index, value := range values {
			row[index] = formatProjectionSnapshotValue(value)
		}
		result = append(result, strings.Join(row, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate %s: %v", name, err)
	}

	return name + "=" + strings.Join(result, ";")
}

func formatProjectionSnapshotValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return "NULL"
	case []byte:
		return string(typed)
	case time.Time:
		return typed.UTC().Format(time.RFC3339Nano)
	default:
		return fmt.Sprint(typed)
	}
}
