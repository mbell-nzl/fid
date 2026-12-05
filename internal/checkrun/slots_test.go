package checkrun

import (
	"errors"
	"testing"
)

func TestCheckSlotsReleaseBetweenNames(t *testing.T) {
	t.Parallel()
	options := retryFixture(t)
	options.Names = []string{"test", "ztest"}
	options.Waiting = func(string) error {
		return errors.New("unexpected slot wait after the previous process exited")
	}
	response, err := Run(t.Context(), options)
	if err != nil || len(response.Checks) != 2 || !response.Complete {
		t.Fatalf("sequential check slots: %+v %v", response, err)
	}
	options.IdempotencyKey = "next-request"
	response, err = Run(t.Context(), options)
	if err != nil || len(response.Checks) != 2 || !response.Complete {
		t.Fatalf("released request slot: %+v %v", response, err)
	}
}
