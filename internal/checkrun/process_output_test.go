package checkrun

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mbell-nzl/fid/internal/checkrecord"
)

func TestProcessKeepsOutputHeadAndTail(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		size    int
		omitted string
	}{
		{0, ""}, {checkrecord.ExcerptLimit - 1, ""}, {checkrecord.ExcerptLimit, ""},
		{checkrecord.ExcerptLimit + 1, "27"}, {32 << 10, "16413"}, {checkrecord.OutputLimit + 100, "10469508"},
	} {
		t.Run(fmt.Sprint(row.size), func(t *testing.T) {
			t.Parallel()
			size := row.size
			raw := ""
			if size > 0 {
				raw = strings.Repeat("h", 2<<10) + strings.Repeat("m", size-(2<<10)-len("\nFAIL final package\n\n \t\n")) + "\nFAIL final package\n\n \t\n"
			}
			got := executeOutputCheck(t, raw)
			if size <= checkrecord.ExcerptLimit {
				if got.OutputExcerpt != raw {
					t.Fatal("output within the excerpt limit was changed")
				}
				return
			}
			// The marker itself occupies space in the 16 KiB budget.
			marker := "\n... " + row.omitted + " bytes omitted ...\n"
			tailBytes := checkrecord.ExcerptLimit - (2 << 10) - len(marker)
			want := raw[:2<<10] + marker + raw[size-tailBytes:]
			if got.OutputExcerpt != want {
				t.Fatalf("excerpt did not keep the head, omission count and tail: length=%d suffix=%q", len(got.OutputExcerpt), got.OutputExcerpt[max(0, len(got.OutputExcerpt)-40):])
			}
		})
	}
}

func TestProcessOutputExcerptRemainsValidUTF8(t *testing.T) {
	t.Parallel()
	for _, row := range []struct{ name, raw, ending string }{
		{"unicode", strings.Repeat("世界🙂", 4096) + "\nFAIL 最後\n", "\nFAIL 最後\n"},
		{"invalid", strings.Repeat("x\xff", 16384) + "\nFAIL final\n", "\nFAIL final\n"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			got := executeOutputCheck(t, row.raw)
			if !utf8.ValidString(got.OutputExcerpt) || len(got.OutputExcerpt) > checkrecord.ExcerptLimit || !strings.HasSuffix(got.OutputExcerpt, row.ending) {
				t.Fatalf("excerpt is invalid, oversized or lost its ending: bytes=%d", len(got.OutputExcerpt))
			}
		})
	}
}

func executeOutputCheck(t *testing.T, raw string) ProcessResult {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "output"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var streamed bytes.Buffer
	got, err := ExecuteProcess(context.Background(), ProcessOptions{Root: root, Definition: Definition{Run: []string{binary, "-test.run=^TestCheckProcessHelper$", "--", "--check-helper", "output"}, Timeout: time.Minute}, Environment: coverEnvironment(t, environment()), Output: &streamed})
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome != "failed" || got.OutputBytes != int64(len(raw)) || got.OutputTruncated != (len(raw) > checkrecord.OutputLimit) || got.OutputDigest != checkrecord.BytesDigest([]byte(raw[:min(len(raw), checkrecord.OutputLimit)])) || streamed.String() != raw {
		t.Fatalf("output metadata or stream differs: outcome=%s bytes=%d truncated=%v digest=%s", got.Outcome, got.OutputBytes, got.OutputTruncated, got.OutputDigest)
	}
	return got
}
