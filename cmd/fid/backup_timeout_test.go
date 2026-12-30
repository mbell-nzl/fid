package main

import (
	"context"
	"testing"

	"github.com/mbell-nzl/fid/internal/backup"
	"github.com/mbell-nzl/fid/internal/cli"
)

func TestBackupTimeoutHasItsOwnRetryableReason(t *testing.T) {
	t.Parallel()
	failure, err := backupFailure(nil, &backup.Error{Kind: backup.KindTimeout, Message: "backup timed out", Detail: "context deadline exceeded", Err: context.DeadlineExceeded})
	if err != nil || failure.Code != cli.CodeRepositoryUnavailable || !failure.Retryable || failure.Details["reason"] != "backup-timeout" {
		t.Fatalf("timeout failure = %+v, %v", failure, err)
	}
}
