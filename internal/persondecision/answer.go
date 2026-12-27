package persondecision

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/policysnapshot"
)

// DelegatedAnswerEffect admits only a named orchestrator and binds its
// answer to the policy in force under the caller's journal lock.
func DelegatedAnswerEffect(conn *sql.DB, lock *journal.WriteLock, loaded policy.Loaded, actor, task, reason string, at time.Time) (string, journal.Effect, error) {
	if !loaded.Effective.AllowsDelegatedAnswer(actor) {
		return "", journal.Effect{}, &DeniedError{Actor: actor}
	}
	id, effect, err := decisionEffect(conn, "answer", actor, "task", task, reason, at)
	if err != nil {
		return "", journal.Effect{}, err
	}
	if err := policysnapshot.Ensure(lock, conn, loaded, at); err != nil {
		return "", journal.Effect{}, err
	}
	var sequence int
	if err := conn.QueryRow(`SELECT sequence FROM policy_snapshots ORDER BY sequence DESC LIMIT 1`).Scan(&sequence); err != nil {
		return "", journal.Effect{}, fmt.Errorf("read answer policy snapshot: %w", err)
	}
	raw, err := journal.MarshalCanonicalJSON(journal.AnswerBinding{PolicySnapshot: sequence})
	if err != nil {
		return "", journal.Effect{}, err
	}
	effect.Values["binding_json"] = string(raw)
	return id, effect, nil
}
