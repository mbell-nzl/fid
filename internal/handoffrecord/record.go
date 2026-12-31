// Package handoffrecord defines the immutable receipt of a builder handing a
// task to review. It contains the evidence needed by the later done evaluator.
package handoffrecord

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/policy"
)

var prPattern = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?/[A-Za-z0-9_.-]+/pull/[1-9][0-9]*$`)
var oidPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

func ValidPR(pr string) bool { return prPattern.MatchString(pr) }

func PRNumber(pr string) string { return pr[strings.LastIndex(pr, "/")+1:] }

type View struct {
	Target         *epicrecord.TaskTarget `json:"target,omitempty"`
	Floor          *policy.Floor          `json:"floor,omitempty"`
	RaisedFrom     *string                `json:"raised_from,omitempty"`
	ID             string                 `json:"id"`
	PR             string                 `json:"pr"`
	Head           string                 `json:"head"`
	Base           string                 `json:"base"`
	RequiredChecks []string               `json:"required_checks"`
	ResultIDs      []string               `json:"result_ids"`
	At             string                 `json:"at"`
}

type Record struct {
	View
	// JudgeBinding observes this resulting comparison, independently of the
	// default-return receipt's pre-update fingerprint. It also binds rework
	// after CHANGES; the JSON name is retained for history.
	JudgeBinding      *fingerprint.Result `json:"judge_binding,omitempty"`
	TaskID            string              `json:"task_id"`
	HoldID            string              `json:"hold_id"`
	Actor             string              `json:"actor"`
	Tree              string              `json:"tree"`
	Lane              string              `json:"lane"`
	PolicySnapshot    int                 `json:"policy_snapshot"`
	DefinitionDigests map[string]string   `json:"definition_digests"`
	ChangedPathBytes  [][]byte            `json:"changed_path_bytes,omitempty"`
	ChangedPaths      []string            `json:"changed_paths"`
	// RepairPathBytes records the subset edited against Git's automatic
	// merge tree, including conflicts. ChangedPaths also covers the ordinary
	// epic-base comparison used for policy selection.
	RepairPathBytes [][]byte `json:"repair_path_bytes,omitempty"`
}

func (record Record) Validate() error {
	if record.ID == "" || record.TaskID == "" || record.HoldID == "" || record.Actor == "" || !ValidPR(record.PR) || !oidPattern.MatchString(record.Head) || !oidPattern.MatchString(record.Tree) || !oidPattern.MatchString(record.Base) || record.PolicySnapshot < 1 {
		return fmt.Errorf("incomplete hand-off identity, comparison or policy")
	}
	if record.Target != nil && !record.Target.Valid() {
		return fmt.Errorf("invalid hand-off epic target")
	}
	if record.Lane != "routine" && record.Lane != "standard" && record.Lane != "assured" {
		return fmt.Errorf("invalid hand-off lane")
	}
	if _, err := time.Parse(time.RFC3339, record.At); err != nil {
		return fmt.Errorf("hand-off time: %w", err)
	}
	if b := record.JudgeBinding; b != nil {
		validAlgorithm := b.Algorithm == fingerprint.Algorithm || b.Algorithm == fingerprint.RepairAlgorithm && record.Target != nil
		if !validAlgorithm || !fingerprintPattern.MatchString(b.Fingerprint) || b.Base != record.Base || b.Head != record.Head {
			return fmt.Errorf("invalid hand-off judge fingerprint binding")
		}
	}
	if record.RequiredChecks == nil || record.ResultIDs == nil || record.DefinitionDigests == nil || record.ChangedPaths == nil || len(record.RequiredChecks) != len(record.ResultIDs) || len(record.DefinitionDigests) != len(record.RequiredChecks) || !slices.IsSorted(record.RequiredChecks) {
		return fmt.Errorf("incomplete hand-off evidence")
	}
	for i, name := range record.RequiredChecks {
		if name == "" || i > 0 && name == record.RequiredChecks[i-1] || record.ResultIDs[i] == "" || record.DefinitionDigests[name] == "" {
			return fmt.Errorf("invalid hand-off check binding")
		}
	}
	if record.ChangedPathBytes != nil {
		if len(record.ChangedPathBytes) != len(record.ChangedPaths) {
			return fmt.Errorf("hand-off path bytes differ from paths")
		}
		for i, path := range record.ChangedPathBytes {
			if string([]rune(string(path))) != string([]rune(record.ChangedPaths[i])) {
				return fmt.Errorf("hand-off path bytes differ from paths")
			}
		}
	}
	return nil
}

var fingerprintPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// SetPaths preserves otherwise unrepresentable Git names alongside the readable
// list. Ordinary receipts keep only the existing changed_paths strings.
func (record *Record) SetPaths(paths []string) {
	record.ChangedPaths = paths
	record.ChangedPathBytes = nil
	for _, path := range paths {
		if !utf8.ValidString(path) {
			record.ChangedPathBytes = policy.PathBytes(paths)
			return
		}
	}
}

func (record Record) Paths() []string {
	if record.ChangedPathBytes != nil {
		return policy.PathsFromBytes(record.ChangedPathBytes)
	}
	return record.ChangedPaths
}

func (record Record) Fields() map[string]any {
	fields := map[string]any{"task_id": record.TaskID, "status": "in_review", "handoff_id": record.ID, "pr": record.PR, "head": record.Head, "base": record.Base, "required_checks": record.RequiredChecks, "result_ids": record.ResultIDs}
	if record.Target != nil {
		fields["target"] = map[string]any{"run_id": record.Target.RunID, "branch": record.Target.Branch}
	}
	return fields
}
