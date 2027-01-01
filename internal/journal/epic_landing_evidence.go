package journal

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/mbell-nzl/fid/internal/checkrecord"

	"github.com/mbell-nzl/fid/internal/epiclanding"
)

const EpicLandingEvidenceFamily = "epic.landing-evidence-recorded"

func EpicLandingEvidenceEffect(r epiclanding.Record) (Effect, error) {
	raw, err := MarshalCanonicalJSON(r)
	if err != nil {
		return Effect{}, err
	}
	return Effect{Op: "insert", Table: "epic_landing_evidence", PK: map[string]any{"id": r.ID},
		Values: map[string]any{"epic_run_id": r.Binding.RunID, "record_json": string(raw)}}, nil
}

func validateEpicLandingEvidence(tx *sql.Tx, event Event) error {
	if event.CommandName != event.EventType || event.Idempotency != nil || event.Repository != nil || event.Aggregate.Sequence != 1 {
		return fmt.Errorf("invalid epic landing evidence event envelope")
	}
	for _, e := range event.Effects {
		if err := validateCurrentEffect(event, e); err != nil {
			return err
		}
	}
	e := event.Effects[len(event.Effects)-1]
	var r epiclanding.Record
	if err := decodeCheckJSON(e.Values["record_json"], &r); err != nil {
		return err
	}
	if e.Table != "epic_landing_evidence" || r.ID != event.Aggregate.ID || r.ID != e.PK["id"] ||
		r.Binding.RunID != e.Values["epic_run_id"] || r.Actor != event.ActorV2.ActorType+":"+event.ActorV2.ActorID ||
		r.At != event.OccurredAt.UTC().Format(time.RFC3339) {
		return fmt.Errorf("epic landing evidence differs from event")
	}
	if err := epiclanding.Admit(tx, r); err != nil {
		return err
	}
	used := map[string]bool{}
	if r.Check != nil {
		if err := validateLandingCheckObservation(r.Check.Result, event.OccurredAt); err != nil {
			return err
		}
		if err := validateEpicFiles(tx, event, r.Check.Result, r.Check.Definition, used); err != nil {
			return err
		}
	}
	for _, artifact := range event.Effects[:len(event.Effects)-1] {
		if artifact.Table != "referenced_artifacts" || !used[fmt.Sprint(artifact.PK["id"])] {
			return fmt.Errorf("landing evidence cannot change unrelated artifacts")
		}
	}
	return nil
}

func validateLandingCheckObservation(result checkrecord.Result, at time.Time) error {
	finished, err := time.Parse(time.RFC3339, result.FinishedAt)
	if err != nil || finished.IsZero() || finished.After(at) ||
		!slices.Contains([]string{"passed", "failed", "timed-out", "cancelled", "spawn-failed", "signaled"}, result.Outcome) ||
		result.OutputBytes < 0 || len(result.OutputExcerpt) > checkrecord.ExcerptLimit || !currentDigest(result.OutputDigest) ||
		result.OutputTruncated != (result.OutputBytes > checkrecord.OutputLimit) || result.Reasons == nil || result.Artifacts == nil || result.RefusedArtifacts == nil {
		return fmt.Errorf("invalid landing check result observation")
	}
	if err := validateCheckTree(result.Tree); err != nil {
		return err
	}
	if result.Outcome == "passed" && (result.ExitCode == nil || *result.ExitCode != 0 || result.Signal != nil) ||
		result.Outcome == "failed" && (result.ExitCode == nil || *result.ExitCode <= 0) ||
		result.Outcome == "signaled" && (result.Signal == nil || result.ExitCode != nil) ||
		result.Outcome == "spawn-failed" && (result.ExitCode != nil || result.Signal != nil) {
		return fmt.Errorf("landing check outcome differs from exit status")
	}
	if result.Toolchain.OS == "" || result.Toolchain.Arch == "" || result.Toolchain.FidVersion == "" ||
		result.Outcome != "spawn-failed" && (!filepath.IsAbs(result.Toolchain.Executable) || !currentDigest(result.Toolchain.Digest)) {
		return fmt.Errorf("landing check toolchain observation incomplete")
	}
	return nil
}
