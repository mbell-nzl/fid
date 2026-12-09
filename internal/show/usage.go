package show

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/mbell-nzl/fid/internal/reviewwork"
	"github.com/mbell-nzl/fid/internal/usagerecord"
)

type Usage struct {
	Total    int64            `json:"total"`
	Sessions int              `json:"sessions"`
	ByRole   map[string]int64 `json:"by_role"`
	ByModel  map[string]int64 `json:"by_model"`
}

func (result *Result) readUsage(root string) error {
	if result.Issue.Kind != "task" {
		return nil
	}
	conn, err := reviewwork.OpenProjection(root)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	rows, err := conn.Query(`SELECT record_json FROM usage_sessions WHERE task_id=? ORDER BY rowid`, result.Issue.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	u := Usage{ByRole: map[string]int64{}, ByModel: map[string]int64{}}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		var r usagerecord.Record
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return err
		}
		if err := r.Validate(); err != nil {
			return err
		}
		if u.Total > math.MaxInt64-r.Counts.Total {
			return fmt.Errorf("task usage total exceeds signed 64-bit range")
		}
		u.Total += r.Counts.Total
		u.Sessions++
		role := r.Role
		if r.Stream != "" {
			role += "." + r.Stream
		}
		u.ByRole[role] += r.Counts.Total
		for model, counts := range r.Models {
			u.ByModel[model] += counts.Total
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if u.Sessions != 0 {
		result.Usage = &u
	}
	return nil
}
func (text textWriter) usage(u *Usage) []string {
	if u == nil {
		return nil
	}
	sessionWord := "sessions"
	if u.Sessions == 1 {
		sessionWord = "session"
	}
	parts := []string{fmt.Sprintf("%s tokens · %d %s", usageTokens(u.Total), u.Sessions, sessionWord)}
	for index, group := range []map[string]int64{u.ByRole, u.ByModel} {
		keys := make([]string, 0, len(group))
		for key := range group {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			label := key
			if role, stream, ok := strings.Cut(key, "."); index == 0 && ok && role == stream {
				label = role
			}
			if label == "" {
				label = "unknown model"
			}
			parts = append(parts, label+" "+usageTokens(group[key]))
		}
	}
	return text.value("Usage", strings.Join(parts, " · "))
}

// usageTokens rounds to three significant figures with decimal SI prefixes.
// Integer arithmetic keeps half-way rounding exact and avoids overflow near
// MaxInt64: the rounded value is never multiplied back into the original scale.
func usageTokens(count int64) string {
	if count < 1000 {
		return strconv.FormatInt(count, 10)
	}
	divisor, places := int64(1), 0
	for count/divisor >= 1000 {
		divisor *= 10
		places++
	}
	rounded := count / divisor
	if count%divisor >= divisor/2 {
		rounded++
	}
	if rounded == 1000 {
		rounded = 100
		places++
	}
	digits := strconv.FormatInt(rounded, 10)
	point := (places+2)%3 + 1
	if point < 3 {
		digits = digits[:point] + "." + digits[point:]
	}
	return digits + []string{"", "k", "M", "G", "T", "P", "E"}[(places+2)/3]
}
