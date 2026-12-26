package journal

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/policy"
)

// AnswerBinding names the exact policy snapshot authorizing a delegated answer.
// The decision's binding_id continues to name the question.
type AnswerBinding struct {
	PolicySnapshot int `json:"policy_snapshot"`
}

func validateDelegatedAnswer(tx *sql.Tx, row map[string]any) error {
	var binding AnswerBinding
	raw, ok := row["binding_json"].(string)
	if !ok || json.Unmarshal([]byte(raw), &binding) != nil || binding.PolicySnapshot <= 0 {
		return fmt.Errorf("delegated answer requires its policy snapshot")
	}
	encoded, err := MarshalCanonicalJSON(binding)
	if err != nil || raw != string(encoded) {
		return fmt.Errorf("delegated answer requires a canonical policy binding")
	}
	var sequence int
	var recorded, source string
	if err := tx.QueryRow(`SELECT sequence,effective_json,source_ref FROM policy_snapshots ORDER BY sequence DESC LIMIT 1`).Scan(&sequence, &recorded, &source); err != nil {
		return fmt.Errorf("read delegated answer policy snapshot: %w", err)
	}
	if sequence != binding.PolicySnapshot || !strings.HasPrefix(source, "origin/") {
		return fmt.Errorf("delegated answer requires the latest default-branch policy snapshot")
	}
	var effective policy.Effective
	if err := json.Unmarshal([]byte(recorded), &effective); err != nil {
		return fmt.Errorf("decode delegated answer policy: %w", err)
	}
	if actor, ok := row["actor"].(string); !ok || !effective.AllowsDelegatedAnswer(actor) {
		return fmt.Errorf("delegated answer actor is not authorized by its policy snapshot")
	}
	return nil
}
