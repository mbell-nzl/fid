package operationlock

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestOperationLockScopeAndCancellation(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	release, err := Acquire(t.Context(), root, "same")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	other, err := Acquire(t.Context(), root, "other")
	if err != nil {
		t.Fatal(err)
	}
	other()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if unlock, err := Acquire(ctx, root, "same"); !errors.Is(err, context.DeadlineExceeded) {
		if unlock != nil {
			unlock()
		}
		t.Fatalf("contender: %v", err)
	}
	release()
	again, err := Acquire(t.Context(), root, "same")
	if err != nil {
		t.Fatal(err)
	}
	again()
}
