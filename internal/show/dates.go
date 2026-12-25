package show

import (
	"time"

	"github.com/mbell-nzl/fid/internal/issues"
)

func datesText(issue issues.IssueDetail, now time.Time) string {
	created := localDate(issue.CreatedAt, now.Location())
	value := "created " + created
	if issue.EditedAt != nil {
		edited := localDate(*issue.EditedAt, now.Location())
		if edited != "unknown" && edited != created {
			value += " · edited " + edited
		}
	}
	return value
}

func localDate(stamp string, location *time.Location) string {
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return "unknown"
	}
	return at.In(location).Format(time.DateOnly)
}
