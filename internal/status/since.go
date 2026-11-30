package status

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"time"
)

type InvalidSince struct{ Value string }

func (e *InvalidSince) Error() string {
	return fmt.Sprintf("invalid --since %q: use a date YYYY-MM-DD or a duration in whole hours or days, such as 36h or 7d", e.Value)
}

var wholeDuration = regexp.MustCompile(`^([0-9]+)([hd])$`)

func mergedWindow(since *string, now time.Time) (time.Time, string, error) {
	if since == nil {
		return now.Add(-24 * time.Hour), "last 24 hours", nil
	}
	if date, err := time.ParseInLocation("2006-01-02", *since, now.Location()); err == nil {
		return date, "since " + date.Format("2006-01-02"), nil
	}
	if match := wholeDuration.FindStringSubmatch(*since); match != nil {
		n, err := strconv.ParseInt(match[1], 10, 64)
		unit := time.Hour
		if match[2] == "d" {
			unit = 24 * time.Hour
		}
		if err == nil && n <= math.MaxInt64/int64(unit) {
			start := now.Add(-time.Duration(n) * unit)
			return start, "since " + start.Format("2006-01-02 15:04"), nil
		}
	}
	return time.Time{}, "", &InvalidSince{Value: *since}
}
