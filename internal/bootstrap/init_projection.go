package bootstrap

import (
	"database/sql"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/journal"
)

type stagedTable struct {
	Schema string
	Rows   [][]any
}

// Discover the whole projection, including future tables. Only these local
// bookkeeping columns are excluded from equality; their values are checked
// separately. Canonical timestamps (including projection_meta.updated_at),
// applied-file stats and digests remain part of the comparison.
func readStagedProjection(path string, started time.Time) (map[string]stagedTable, error) {
	conn, err := fiddb.Open(path)
	if err != nil {
		return nil, err
	}
	defer closeBootstrapDB(conn)
	if err := validateStagedRecording(conn, started); err != nil {
		return nil, err
	}
	rows, err := conn.Query(`SELECT name, sql FROM sqlite_master WHERE type='table' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list projection tables: %w", err)
	}
	tables := map[string]stagedTable{}
	for rows.Next() {
		var name, schema string
		if err := rows.Scan(&name, &schema); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("read projection table: %w", err)
		}
		tables[name] = stagedTable{Schema: schema}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, fmt.Errorf("list projection tables: %w", err)
	}
	for name, table := range tables {
		table.Rows, err = readStagedRows(conn, name)
		if err != nil {
			return nil, err
		}
		tables[name] = table
	}
	return tables, nil
}

func validateStagedRecording(conn *sql.DB, started time.Time) error {
	var invalid int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM projection_files WHERE recorded_at_ns < ? OR recorded_at_ns > ?`, started.UnixNano(), time.Now().UnixNano()).Scan(&invalid); err != nil {
		return fmt.Errorf("validate projection recording time: %w", err)
	}
	if invalid != 0 {
		return fmt.Errorf("invalid projection recording time in %d files", invalid)
	}
	return journal.ValidateProjectionBuild(conn)
}

func readStagedRows(conn *sql.DB, table string) ([][]any, error) {
	columns, order, err := stagedColumns(conn, table)
	if err != nil {
		return nil, err
	}
	rows, err := conn.Query("SELECT " + strings.Join(columns, ",") + " FROM " + quoteStagedIdentifier(table) + " ORDER BY " + strings.Join(order, ","))
	if err != nil {
		return nil, fmt.Errorf("query projection table %q: %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	var result [][]any
	for rows.Next() {
		values, pointers := make([]any, len(columns)), make([]any, len(columns))
		for index := range values {
			pointers[index] = &values[index]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, fmt.Errorf("read projection table %q: %w", table, err)
		}
		result = append(result, values)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read projection table %q: %w", table, err)
	}
	return result, nil
}

func stagedColumns(conn *sql.DB, table string) ([]string, []string, error) {
	rows, err := conn.Query(`SELECT name, pk FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		return nil, nil, fmt.Errorf("inspect projection table %q: %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	var columns []string
	primary := map[int]string{}
	for rows.Next() {
		var name string
		var pk int
		if err := rows.Scan(&name, &pk); err != nil {
			return nil, nil, fmt.Errorf("inspect projection column: %w", err)
		}
		if table == "projection_files" && name == "recorded_at_ns" || table == "projection_validation" && (name == "vcs_revision" || name == "vcs_modified") {
			continue
		}
		columns = append(columns, quoteStagedIdentifier(name))
		if pk > 0 {
			primary[pk] = quoteStagedIdentifier(name)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("inspect projection columns: %w", err)
	}
	var order []string
	for index := 1; index <= len(primary); index++ {
		order = append(order, primary[index])
	}
	// A retained legacy table has no declared PK. Compare its entire multiset
	// of rows; sorting all columns also breaks ties for nullable SQLite PKs.
	order = append(order, columns...)
	return columns, order, nil
}

func compareStagedProjections(before, after map[string]stagedTable) error {
	names := func(tables map[string]stagedTable) []string {
		result := make([]string, 0, len(tables))
		for name := range tables {
			result = append(result, name)
		}
		sort.Strings(result)
		return result
	}
	if !reflect.DeepEqual(names(before), names(after)) {
		return fmt.Errorf("projection tables differ")
	}
	for _, name := range names(before) {
		if !reflect.DeepEqual(before[name], after[name]) {
			return fmt.Errorf("projection table %q differs", name)
		}
	}
	return nil
}

func quoteStagedIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
