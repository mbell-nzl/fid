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
		{checkrecord.ExcerptLimit + 1, "108"}, {32 << 10, "16493"}, {checkrecord.OutputLimit + 100, "10469588"},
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
			marker := "\n... " + row.omitted + " bytes omitted, output " + got.OutputDigest + " ...\n"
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

func TestProcessOutputOmissionDigitBoundaries(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name, raw string
		omitted   int
	}{
		{"ascii-180", strings.Repeat("h", 2<<10) + strings.Repeat("x", 14395) + "\nFAIL package\n", 180},
		{"ascii-181", strings.Repeat("h", 2<<10) + strings.Repeat("x", 14396) + "\nFAIL package\n", 181},
		{"unicode-99-100-cycle", strings.Repeat("h", 2048) + strings.Repeat("🙂x", 2878) + "xxxx\nFAIL package\n", 179},
		{"ascii-1080", strings.Repeat("h", 2<<10) + strings.Repeat("x", 15294) + "\nFAIL package\n", 1080},
		{"ascii-1081", strings.Repeat("h", 2<<10) + strings.Repeat("x", 15295) + "\nFAIL package\n", 1081},
		{"ascii-999", strings.Repeat("h", 2<<10) + strings.Repeat("x", 15214) + "\nFAIL package\n", 999},
		{"ascii-1001", strings.Repeat("h", 2<<10) + strings.Repeat("x", 15215) + "\nFAIL package\n", 1001},
		{"ascii-9999", strings.Repeat("h", 2<<10) + strings.Repeat("x", 24213) + "\nFAIL package\n", 9999},
		{"ascii-10001", strings.Repeat("h", 2<<10) + strings.Repeat("x", 24214) + "\nFAIL package\n", 10001},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			got := executeOutputCheck(t, row.raw)
			marker := fmt.Sprintf("\n... %d bytes omitted, output %s ...\n", row.omitted, got.OutputDigest)
			head, tail, ok := strings.Cut(got.OutputExcerpt, marker)
			if !ok || head != row.raw[:2<<10] || !utf8.ValidString(got.OutputExcerpt) || len(got.OutputExcerpt) > checkrecord.ExcerptLimit {
				t.Fatalf("excerpt missing expected head or marker, invalid or oversized: bytes=%d", len(got.OutputExcerpt))
			}
			// These inputs are valid UTF-8. Any replacement rune at the tail's
			// cut stands for one omitted leading continuation byte.
			originalTail := len(tail)
			if strings.HasPrefix(tail, "�") {
				originalTail -= len("�") - 1
				tail = strings.TrimPrefix(tail, "�")
			}
			if row.omitted != len(row.raw)-len(head)-originalTail || !strings.HasSuffix(row.raw, tail) || !strings.HasSuffix(tail, "\nFAIL package\n") || got.ExitCode == nil || *got.ExitCode != 3 {
				t.Fatalf("excerpt lost output or miscounted omitted bytes: omitted=%d, tail bytes=%d, exit=%v", row.omitted, originalTail, got.ExitCode)
			}
		})
	}
}

func TestProcessOutputInvalidUTF8Boundaries(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("h", 2<<10)
	for _, row := range []struct {
		name, raw, head, ending string
		headBytes               int
	}{
		{"review-16500-bytes", head + strings.Repeat("x\xff", 7226), head, "x�", len(head)},
		{"odd-output-size", head + strings.Repeat("x\xff", 7226) + "x", head, "�x", len(head)},
		{"longer-invalid-runs", head + strings.Repeat("x\xff\xfe", 5000), head, "x�", len(head)},
		{"invalid-run-at-end", head + strings.Repeat("x", 15000) + strings.Repeat("\xff", 100), head, "x�", len(head)},
		{"invalid-head", strings.Repeat("x\xff", 1024) + strings.Repeat("m", 20000) + "\nFAIL package\n", strings.Repeat("x�", 512), "\nFAIL package\n", 1024},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			got := executeOutputCheck(t, row.raw)
			if !utf8.ValidString(got.OutputExcerpt) || len(got.OutputExcerpt) > checkrecord.ExcerptLimit || !strings.HasPrefix(got.OutputExcerpt, row.head+"\n") || !strings.HasSuffix(got.OutputExcerpt, row.ending) || got.ExitCode == nil || *got.ExitCode != 3 {
				t.Fatalf("excerpt invalid, oversized or lost output: bytes=%d, exit=%v", len(got.OutputExcerpt), got.ExitCode)
			}
			marker, tail, ok := strings.Cut(got.OutputExcerpt[len(row.head)+1:], "\n")
			var omitted int
			var digest string
			if n, err := fmt.Sscanf(marker, "... %d bytes omitted, output %s ...", &omitted, &digest); !ok || err != nil || n != 2 || digest != got.OutputDigest || omitted <= 0 || omitted > len(row.raw)-row.headBytes {
				t.Fatalf("invalid omission marker: %q", marker)
			}
			if want := strings.ToValidUTF8(row.raw[row.headBytes+omitted:], "�"); tail != want {
				t.Fatalf("omitted count does not describe retained original bytes: omitted=%d, tail bytes=%d, want bytes=%d", omitted, len(tail), len(want))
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
