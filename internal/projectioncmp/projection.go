// Package projectioncmp compares the canonical contents of derived projections.
package projectioncmp

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	fiddb "github.com/mbell-nzl/fid/internal/db"
)

type Snapshot map[string][]string

// Discover the whole projection, including future tables. Only these local
// bookkeeping columns are excluded from equality; their values are checked
// separately. Canonical timestamps (including projection_meta.updated_at),
// applied-file stats and digests remain part of the comparison.
func ReadFile(path string, build Build) (Snapshot, error) {
	conn, err := fiddb.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	if err := ValidateLocal(conn, time.Unix(0, 1), build, true); err != nil {
		return nil, err
	}
	return Read(conn)
}

// Read discovers every table and compares schema and rows in primary-key order.
// Call ValidateLocal separately for the three excluded bookkeeping columns.
func Read(conn *sql.DB) (Snapshot, error) {
	rows, err := conn.Query(`SELECT name, sql FROM sqlite_master WHERE type='table' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list projection tables: %w", err)
	}
	tables := Snapshot{}
	for rows.Next() {
		var name, schema string
		if err := rows.Scan(&name, &schema); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("read projection table: %w", err)
		}
		tables[name] = []string{"schema:" + schema}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, fmt.Errorf("list projection tables: %w", err)
	}
	for name, table := range tables {
		rows, err := readRows(conn, name)
		if err != nil {
			return nil, err
		}
		tables[name] = append(table, rows...)
	}
	return tables, nil
}

// Build identifies the admission rules used by a fid executable.
type Build struct {
	Revision string
	Modified bool
}

func BuildFromInfo(info *debug.BuildInfo) Build {
	var build Build
	if info != nil {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				build.Revision = setting.Value
			case "vcs.modified":
				build.Modified = setting.Value == "true"
			}
		}
	}
	return build
}

func CurrentBuild() Build {
	info, _ := debug.ReadBuildInfo()
	return BuildFromInfo(info)
}

// ValidateLocal checks excluded local fields independently. Partial replay may
// not have completed a full validation yet; requireBuild is true for a complete
// initialized/rebuilt ledger and false only for partial-projection assertions.
func ValidateLocal(conn *sql.DB, started time.Time, build Build, requireBuild bool) error {
	var exists int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='projection_files'`).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		if requireBuild {
			return fmt.Errorf("missing projection recording tables")
		}
		return nil
	}
	var invalid int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM projection_files WHERE recorded_at_ns < ? OR recorded_at_ns > ?`, started.UnixNano(), time.Now().UnixNano()).Scan(&invalid); err != nil {
		return fmt.Errorf("validate projection recording time: %w", err)
	}
	if invalid != 0 {
		return fmt.Errorf("invalid projection recording time in %d files", invalid)
	}
	var stored Build
	err := conn.QueryRow(`SELECT vcs_revision,vcs_modified FROM projection_validation WHERE key='default'`).Scan(&stored.Revision, &stored.Modified)
	if err == sql.ErrNoRows && !requireBuild {
		return nil
	}
	if err != nil {
		return fmt.Errorf("validate projection validation build: %w", err)
	}
	if stored != build {
		return fmt.Errorf("projection validation build differs from this fid")
	}
	return nil
}

func readRows(conn *sql.DB, table string) ([]string, error) {
	columns, order, err := tableColumns(conn, table)
	if err != nil {
		return nil, err
	}
	// Unary + preserves SQLite's value and storage class while removing the
	// declared column type, so the driver cannot normalize DATETIME text.
	expressions := make([]string, len(columns))
	for index, column := range columns {
		expressions[index] = "+" + column
	}
	rows, err := conn.Query("SELECT " + strings.Join(expressions, ",") + " FROM " + quoteIdentifier(table) + " ORDER BY " + strings.Join(order, ","))
	if err != nil {
		return nil, fmt.Errorf("query projection table %q: %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	var result []string
	for rows.Next() {
		values, pointers := make([]any, len(columns)), make([]any, len(columns))
		for index := range values {
			pointers[index] = &values[index]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, fmt.Errorf("read projection table %q: %w", table, err)
		}
		for index, value := range values {
			values[index], err = encodeSQLiteValue(value)
			if err != nil {
				return nil, fmt.Errorf("encode projection table %q column %s: %w", table, columns[index], err)
			}
		}
		encoded, err := json.Marshal(values)
		if err != nil {
			return nil, fmt.Errorf("encode projection row: %w", err)
		}
		result = append(result, string(encoded))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read projection table %q: %w", table, err)
	}
	return result, nil
}

type sqliteValue struct {
	Type  string
	Value string
}

// Keep all five storage classes distinct. Base64 preserves arbitrary text and
// BLOB bytes; integer decimals and float bits preserve the full numeric values.
func encodeSQLiteValue(value any) (sqliteValue, error) {
	switch value := value.(type) {
	case nil:
		return sqliteValue{Type: "null"}, nil
	case int64:
		return sqliteValue{Type: "integer", Value: strconv.FormatInt(value, 10)}, nil
	case float64:
		return sqliteValue{Type: "real", Value: strconv.FormatUint(math.Float64bits(value), 16)}, nil
	case string:
		return sqliteValue{Type: "text", Value: base64.StdEncoding.EncodeToString([]byte(value))}, nil
	case []byte:
		return sqliteValue{Type: "blob", Value: base64.StdEncoding.EncodeToString(value)}, nil
	default:
		return sqliteValue{}, fmt.Errorf("unexpected SQLite value type %T", value)
	}
}

func tableColumns(conn *sql.DB, table string) ([]string, []string, error) {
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
		columns = append(columns, quoteIdentifier(name))
		if pk > 0 {
			primary[pk] = quoteIdentifier(name)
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

func Compare(before, after Snapshot) error {
	names := func(tables Snapshot) []string {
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

func quoteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
