package journal

import (
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
)

func validateEpicResults(tx *sql.Tx, event Event, count int) error {
	list, _, _, err := epicplan.Read(tx, event.Aggregate.ID)
	if err != nil {
		return err
	}
	merges, err := epicplan.Merges(tx, event.Aggregate.ID)
	if err != nil {
		return err
	}
	person := event.EventType == "epic.validation.pass"
	var landing *epicrecord.LandingBinding
	if !person {
		var result epicplan.Result
		if err := decodeCheckJSON(event.Effects[len(event.Effects)-1].Values["result_json"], &result); err != nil {
			return err
		}
		landing = result.Landing
		if landing != nil {
			if landing.EpicID != event.Aggregate.ID {
				return fmt.Errorf("landing verification differs from epic")
			}
			if _, err := epicmerge.AdmitLanding(tx, *landing); err != nil {
				return err
			}
		}
	}
	seen := map[string]bool{}
	usedArtifacts := map[string]bool{}
	for _, e := range event.Effects[:count] {
		if e.Table == "person_decisions" || e.Table == "referenced_artifacts" {
			continue
		}
		if e.Table != "epic_validation_results" || !currentKeys(e.Values, "epic_id ordinal generation record_json") {
			return fmt.Errorf("invalid validation result row")
		}
		var p epicplan.Pass
		if err := decodeCheckJSON(e.Values["record_json"], &p); err != nil {
			return err
		}
		var v epicplan.Validation
		for _, candidate := range list {
			if candidate.ID == p.ValidationID {
				v = candidate
			}
		}
		if person && len(seen) == 0 {
			landing = p.Landing
		}
		if !reflect.DeepEqual(landing, p.Landing) {
			return fmt.Errorf("validation batch mixes landing bindings")
		}
		if v.ID == "" || seen[v.ID] || p.ID != e.PK["id"] || p.EpicID != event.Aggregate.ID || e.Values["epic_id"] != p.EpicID || !currentValuesEqual(e.Values["ordinal"], v.Ordinal) || !currentValuesEqual(e.Values["generation"], v.Generation) || p.Generation != v.Generation || p.Actor != event.ActorV2.ActorType+":"+event.ActorV2.ActorID || p.At != event.OccurredAt.UTC().Format(time.RFC3339) || !slices.Equal(p.Merges, merges) || (len(p.Commit) != 40 || strings.Trim(p.Commit, "0123456789abcdef") != "") {
			return fmt.Errorf("validation result differs from current validation, actor or merges")
		}
		if landing != nil {
			if err := validateLandingPass(tx, v, p); err != nil {
				return err
			}
		}
		if v.AfterLanding != "" {
			if err := epicplan.RequireLanding(tx, p.EpicID, merges); err != nil {
				return err
			}
		}
		if err := validateRecipeDigest(tx, v, p); err != nil {
			return err
		}
		seen[v.ID] = true
		if person {
			if count != 2 || strings.HasPrefix(v.Verifier, "check:") || p.Outcome != "passed" || p.Check != nil || p.Definition != nil {
				return fmt.Errorf("person passes apply only to review or human validations")
			}
			d := event.Effects[0]
			if d.Table != "person_decisions" || !currentKeys(d.Values, "kind actor subject_type subject_id reason binding_id decided_at binding_json") || d.PK["id"] != p.DecisionID || d.Values["kind"] != "pass-validation" || d.Values["actor"] != p.Actor || d.Values["subject_type"] != "epic" || d.Values["subject_id"] != p.EpicID || d.Values["binding_id"] != v.ID || d.Values["decided_at"] != p.At {
				return fmt.Errorf("validation pass requires its person decision")
			}
			var binding epicplan.Pass
			if err := decodeCheckJSON(d.Values["binding_json"], &binding); err != nil {
				return err
			}
			binding.ID = p.ID
			if epicChangeJSON(binding) != epicChangeJSON(p) {
				return fmt.Errorf("validation pass decision differs from result")
			}
			if reason, ok := d.Values["reason"].(string); !ok || strings.TrimSpace(reason) == "" {
				return fmt.Errorf("validation pass requires reason")
			}
		} else {
			if !strings.HasPrefix(v.Verifier, "check:") || p.Check == nil || p.Definition == nil || p.DecisionID != "" || (p.Outcome != "passed" && p.Outcome != "failed") {
				return fmt.Errorf("check validation requires execution evidence")
			}
			if len(p.Definition.Run) == 0 || p.Definition.Timeout <= 0 || p.Check.Counts && p.Check.Tree.Head != p.Commit || p.Check.Counts != (p.Outcome == "passed") || p.Check.Counts && (p.Check.Outcome != "passed" || p.Check.ExitCode == nil || *p.Check.ExitCode != 0 || p.Check.Signal != nil || p.Check.Tree.Dirty || len(p.Check.Reasons) > 0 || len(p.Check.RefusedArtifacts) > 0) {
				return fmt.Errorf("validation check result does not qualify")
			}
			if err := validateEpicFiles(tx, event, *p.Check, *p.Definition, usedArtifacts); err != nil {
				return err
			}
		}
	}
	for _, e := range event.Effects {
		if e.Table == "referenced_artifacts" {
			id, _ := e.PK["id"].(string)
			if !usedArtifacts[id] {
				return fmt.Errorf("verification cannot change unrelated artifacts")
			}
		}
	}
	if person && len(seen) != 1 {
		return fmt.Errorf("person pass requires exactly one validation result")
	}
	if !person {
		if landing == nil {
			eligible, err := epicrecord.ReadEligibility(tx, event.Aggregate.ID)
			if err != nil {
				return err
			}
			if !eligible.CanClose() {
				return fmt.Errorf("validation verification requires no open tasks")
			}
		}
		for _, v := range list {
			if strings.HasPrefix(v.Verifier, "check:") && (landing == nil || v.AfterLanding == "") && !seen[v.ID] {
				return fmt.Errorf("verify must record each check validation")
			}
		}
	}
	return nil
}

func validateRecipeDigest(tx *sql.Tx, v epicplan.Validation, p epicplan.Pass) error {
	if p.RecipeDigest != "" {
		if v.Verifier != "human" || !epicplan.ValidDocumentDigest(p.RecipeDigest) {
			return fmt.Errorf("invalid recipe digest for validation result")
		}
	} else if v.Verifier == "human" {
		a, err := epicplan.LatestApproval(tx, p.EpicID)
		if err != nil {
			return err
		}
		if a.Binding.Snapshot != nil && a.Binding.Snapshot.Documents != nil {
			return fmt.Errorf("human validation pass requires its recipe digest")
		}
	}
	return nil
}

func validateLandingPass(tx *sql.Tx, v epicplan.Validation, p epicplan.Pass) error {
	b := *p.Landing
	if v.AfterLanding != "" || b.EpicID != p.EpicID || b.Head != p.Commit {
		return fmt.Errorf("before-landing validation must cover the epic's exact head")
	}
	run, err := epicmerge.AdmitLanding(tx, b)
	if err != nil {
		return err
	}
	if p.Check != nil {
		at, err := time.Parse(time.RFC3339, p.At)
		if err != nil {
			return err
		}
		if err := validateLandingCheckObservation(*p.Check, at); err != nil {
			return err
		}
		if p.Check.Counts && p.Check.Tree.Tree != b.Tree {
			return fmt.Errorf("validation check did not pass on the landing tree")
		}
	}
	if v.Verifier == "human" && !slices.ContainsFunc(run.Plan.Snapshot.Documents.Files, func(d epicplan.Document) bool {
		return d.Subject == v.ID && d.Path == v.Recipe && !d.Missing && d.Digest == p.RecipeDigest
	}) {
		return fmt.Errorf("landing validation requires the approved recipe")
	}
	return nil
}
