package checkrun

import (
	"context"
	"testing"
	"time"
)

func TestCheckSlotsReleaseBetweenNames(t *testing.T) {
	t.Parallel()
	options := retryFixture(t)
	options.Names = []string{"test", "ztest"}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	response, err := Run(ctx, options)
	if err != nil || len(response.Checks) != 2 || !response.Complete {
		t.Fatalf("sequential check slots: %+v %v", response, err)
	}
	options.IdempotencyKey = "next-request"
	response, err = Run(ctx, options)
	if err != nil || len(response.Checks) != 2 || !response.Complete {
		t.Fatalf("released request slot: %+v %v", response, err)
	}
}
