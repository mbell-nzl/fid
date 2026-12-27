// Package usagereport compares completed tasks using recorded session usage.
package usagereport

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	"github.com/mbell-nzl/fid/internal/usagerecord"
)

type Filters struct {
	Epic  string `json:"epic"`
	Since string `json:"since"`
	Until string `json:"until"`
}

type Options struct {
	WorkspaceRoot string
	MigrationsFS  fs.FS
	Filters
}

type Tokens struct {
	Fresh     int64 `json:"fresh"`
	CacheRead int64 `json:"cache_read"`
	Total     int64 `json:"total"`
}

type Usage struct {
	Sessions int `json:"sessions"`
	Tokens
}

type Task struct {
	Attribution string `json:"attribution,omitempty"`
	ID          string `json:"id"`
	Automatic   bool   `json:"automatic"`
	Lane        string `json:"lane"`
	CompletedAt string `json:"completed_at"`
	Usage
	ByRole    map[string]Usage `json:"by_role"`
	ByModel   map[string]Usage `json:"by_model"`
	ByTool    map[string]Usage `json:"by_tool"`
	completed time.Time
}

type Comparison struct {
	Tasks       int          `json:"tasks"`
	MedianFresh *json.Number `json:"median_fresh"`
	MedianTotal *json.Number `json:"median_total"`
}

type Summary struct {
	All    Comparison            `json:"all"`
	ByLane map[string]Comparison `json:"by_lane"`
}

type Result struct {
	Filters Filters `json:"filters"`
	Tasks   []Task  `json:"tasks"`
	Summary Summary `json:"summary"`
}

type InputError struct{ Argument, Message string }

func (e *InputError) Error() string { return e.Message }

// Validate checks date-only UTC bounds before a project is opened.
func (f Filters) Validate() error {
	for _, field := range []struct{ name, value string }{{"since", f.Since}, {"until", f.Until}} {
		if field.value == "" {
			continue
		}
		if _, err := time.Parse(time.DateOnly, field.value); err != nil {
			return &InputError{Argument: "--" + field.name, Message: "--" + field.name + " must be YYYY-MM-DD"}
		}
	}
	if f.Since != "" && f.Until != "" && f.Since > f.Until {
		return &InputError{Argument: "--until", Message: "--until must be on or after --since"}
	}
	return nil
}

// Read refreshes the derived projection, then reads a single SQLite snapshot.
// It appends no Event, changes no task, and needs no network or policy reads.
func Read(options Options) (Result, error) {
	if err := options.Validate(); err != nil {
		return Result{}, err
	}
	if options.WorkspaceRoot == "" || options.MigrationsFS == nil {
		return Result{}, fmt.Errorf("usage report requires a workspace and migrations")
	}
	if _, err := journal.EnsureProjectionFresh(options.WorkspaceRoot, options.MigrationsFS); err != nil {
		return Result{}, err
	}
	conn, err := reviewwork.OpenProjection(options.WorkspaceRoot)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = conn.Close() }()
	return readProjection(conn, options.Filters)
}

func readProjection(conn *sql.DB, filters Filters) (Result, error) {
	if err := filters.Validate(); err != nil {
		return Result{}, err
	}
	result := Result{Filters: filters, Tasks: []Task{}, Summary: Summary{ByLane: map[string]Comparison{}}}
	query := `SELECT i.id, COALESCE(i.lane,''), json_extract(c.record_json,'$.at'), u.record_json, COALESCE(m.record_json,'')
 FROM issues i JOIN completions c ON c.task_id=i.id JOIN usage_sessions u ON u.task_id=i.id LEFT JOIN merge_observations m ON m.id=c.merge_id
 WHERE i.kind='task' AND i.status='done'`
	args := []any{}
	if filters.Epic != "" {
		query += ` AND i.parent_id=?`
		args = append(args, filters.Epic)
	}
	query += ` ORDER BY i.id, u.rowid`
	tx, err := conn.Begin()
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(query, args...)
	if err != nil {
		return Result{}, fmt.Errorf("read usage report: %w", err)
	}
	defer func() { _ = rows.Close() }()
	indices := map[string]int{}
	merges := map[string]mergerecord.Merge{}
	for rows.Next() {
		var id, lane, at, raw string
		var mergeRaw string
		if err := rows.Scan(&id, &lane, &at, &raw, &mergeRaw); err != nil {
			return Result{}, fmt.Errorf("scan usage report: %w", err)
		}
		completed, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return Result{}, fmt.Errorf("task %s completion time: %w", id, err)
		}
		date := completed.UTC().Format(time.DateOnly)
		if filters.Since != "" && date < filters.Since || filters.Until != "" && date > filters.Until {
			continue
		}
		index, exists := indices[id]
		if !exists {
			if mergeRaw != "" {
				var merge mergerecord.Merge
				if err := json.Unmarshal([]byte(mergeRaw), &merge); err != nil {
					return Result{}, err
				}
				merges[id] = merge
			}
			index, indices[id] = len(result.Tasks), len(result.Tasks)
			result.Tasks = append(result.Tasks, Task{ID: id, Lane: lane, CompletedAt: completed.UTC().Format(time.RFC3339Nano), completed: completed,
				ByRole: map[string]Usage{}, ByModel: map[string]Usage{}, ByTool: map[string]Usage{}})
		}
		if err := result.Tasks[index].addRecord(raw); err != nil {
			return Result{}, fmt.Errorf("task %s usage: %w", id, err)
		}
	}
	if err := rows.Err(); err != nil {
		return Result{}, fmt.Errorf("iterate usage report: %w", err)
	}
	if err := rows.Close(); err != nil {
		return Result{}, err
	}
	for i := range result.Tasks {
		task := &result.Tasks[i]
		merge, ok := merges[task.ID]
		if !ok {
			continue
		}
		merge, err := mergerecord.ResolveAttribution(tx, merge)
		if err != nil {
			return Result{}, err
		}
		task.Attribution, task.Automatic = merge.Kind(), merge.Automatic
	}
	sort.Slice(result.Tasks, func(i, j int) bool {
		a, b := result.Tasks[i], result.Tasks[j]
		if a.completed.Equal(b.completed) {
			return a.ID < b.ID
		}
		return a.completed.Before(b.completed)
	})
	result.summarize()
	return result, nil
}

func (task *Task) addRecord(raw string) error {
	var record usagerecord.Record
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		return fmt.Errorf("decode session: %w", err)
	}
	if err := record.Validate(); err != nil {
		return fmt.Errorf("validate session: %w", err)
	}
	if record.TaskID != task.ID {
		return fmt.Errorf("session belongs to another task")
	}
	counts := tokenCounts(record.Counts)
	if err := task.add(counts); err != nil {
		return err
	}
	role := record.Role
	if record.Stream != "" {
		role += "." + record.Stream
	}
	if err := addGroup(task.ByRole, role, counts); err != nil {
		return err
	}
	if err := addGroup(task.ByTool, record.Format, counts); err != nil {
		return err
	}
	for model, counts := range record.Models {
		if err := addGroup(task.ByModel, model, tokenCounts(counts)); err != nil {
			return err
		}
	}
	return nil
}

func tokenCounts(c usagerecord.Counts) Tokens {
	// Validated records already bound every category and their sum to int64.
	return Tokens{Fresh: c.Input + c.Output, CacheRead: c.CacheRead, Total: c.Total}
}

func (u *Usage) add(c Tokens) error {
	if u.Fresh > math.MaxInt64-c.Fresh || u.CacheRead > math.MaxInt64-c.CacheRead || u.Total > math.MaxInt64-c.Total {
		return fmt.Errorf("token count overflow in usage report")
	}
	u.Fresh += c.Fresh
	u.CacheRead += c.CacheRead
	u.Total += c.Total
	u.Sessions++
	return nil
}

func addGroup(groups map[string]Usage, key string, counts Tokens) error {
	u := groups[key]
	if err := u.add(counts); err != nil {
		return err
	}
	groups[key] = u
	return nil
}

func (result *Result) summarize() {
	lanes := map[string][]Task{}
	for _, task := range result.Tasks {
		lanes[task.Lane] = append(lanes[task.Lane], task)
	}
	result.Summary.All = compare(result.Tasks)
	for lane, tasks := range lanes {
		result.Summary.ByLane[lane] = compare(tasks)
	}
}

func compare(tasks []Task) Comparison {
	fresh, total := make([]int64, len(tasks)), make([]int64, len(tasks))
	for i, task := range tasks {
		fresh[i], total[i] = task.Fresh, task.Total
	}
	return Comparison{Tasks: len(tasks), MedianFresh: median(fresh), MedianTotal: median(total)}
}

// JSON numbers preserve exact integer and half-token medians beyond 2^53.
func median(values []int64) *json.Number {
	if len(values) == 0 {
		return nil
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	lo, hi := values[(len(values)-1)/2], values[len(values)/2]
	value := strconv.FormatInt(lo+(hi-lo)/2, 10)
	if (hi-lo)%2 != 0 {
		value += ".5"
	}
	number := json.Number(value)
	return &number
}
