package checkrun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestObservationChangeBeforeLockRefusesCheckStart(t *testing.T) {
	t.Parallel()
	options := retryFixture(t)
	changed := false
	options.beforeWrite = func() {
		if !changed {
			changed = true
			if err := os.WriteFile(filepath.Join(options.WorkspaceRoot, "concurrent.txt"), []byte("edited after preview\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, err := Run(context.Background(), options)
	if err == nil || !strings.Contains(err.Error(), "evidence changed; retry") {
		t.Fatalf("stale pre-lock observation accepted: %v", err)
	}
	if err := options.write(func(db store) error {
		var starts int
		if err := db.conn.QueryRow(`SELECT count(*) FROM check_starts`).Scan(&starts); err != nil {
			return err
		}
		if starts != 0 {
			t.Fatalf("stale observation recorded %d starts", starts)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
