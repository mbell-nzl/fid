package show

import (
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
)

func TestIssueDatesUseLocalCalendarDays(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, created string
		edited        *string
		want          string
	}{
		{"unrecorded creation", "", nil, "created unknown"},
		{"unrecorded creation with edit", "", datePointer("2026-12-21T10:00:00Z"), "created unknown · edited 2026-12-21"},
		{"no edit", "2026-12-20T18:00:00Z", nil, "created 2026-12-21"},
		{"same local day", "2026-12-20T18:00:00Z", datePointer("2026-12-21T10:00:00Z"), "created 2026-12-21"},
		{"different local days", "2026-12-20T10:00:00Z", datePointer("2026-12-20T12:00:00Z"), "created 2026-12-20 · edited 2026-12-21"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := textTask()
			result.Now = time.Date(2026, 12, 25, 12, 0, 0, 0, time.FixedZone("NZDT", 13*60*60))
			result.Issue.CreatedAt = tc.created
			result.Issue.EditedAt = tc.edited
			got := writeText(t, result, display.Renderer{})
			if want := "  Dates       " + tc.want + "\n"; !strings.Contains(got, want) {
				t.Fatalf("show missing %q:\n%s", want, got)
			}
		})
	}
}

func datePointer(value string) *string { return &value }
