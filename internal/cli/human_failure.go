package cli

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// HumanFailureText contains escaped text without display styling. Canonical
// producers bound Summary; diagnostics retain their existing message evidence.
// Reason includes its label, which counts toward the existing 200-scalar budget.
type HumanFailureText struct {
	Summary, Reason, Next string
}

// HumanFailureParts selects evidence and guidance from the same failure as JSON.
// The command boundary adds display roles and layout without another cut.
func HumanFailureParts(operation, leaf string, failure Failure, hasInput bool) HumanFailureText {
	reason := "reason: " + string(failure.Code)
	if detail := humanKeyDetail(failure, operation, leaf); detail != "" {
		reason += "; " + detail
	}
	return HumanFailureText{
		Summary: EscapeControlText(failure.Message),
		Reason:  cutHumanReason(EscapeControlText(reason)),
		Next:    EscapeControlText(humanNext(failure, operation, leaf, hasInput)),
	}
}

func cutHumanReason(text string) string {
	values := []rune(text)
	if len(values) <= 200 {
		return text
	}
	return string(values[:escapedPrefix(values, 200)]) + "…"
}

func humanKeyDetail(failure Failure, operation, leaf string) string {
	details := failure.Details
	switch failure.Code {
	case CodeAuthorityDenied:
		actor, _ := humanScalar(details["actor_id"])
		return "actor_id=" + actor

	case CodeJournalReplayStopped:
		if details["reason"] == "schema-unsupported" {
			return "schema-unsupported; this journal contains unsupported history"
		}
	case CodeIdempotencyConflict:
		return "differing fields: " + strings.Join(humanStrings(details["differing_fields"]), ",")
	case CodeTransitionNotPermitted:
		rules := strings.Join(humanStrings(details["unsatisfied"]), ",")
		if rules == "use-start" || rules == "use-hand-off" || rules == "task-already-started" {
			return fmt.Sprintf("from_state=%v, to_state=%v, unsatisfied=%s", details["from_state"], details["to_state"], rules)
		}
		return rules

	case CodeInvalidArgument:
		allowed := humanStrings(details["allowed"])
		for i, hint := range allowed {
			if hint == "accepted "+operation+" input" {
				allowed[i] = "accepted " + leaf + " input"
			}
		}
		return "argument=" + fmt.Sprint(details["argument"]) + ", allowed=" + strings.Join(allowed, "|")
	}
	names := make([]string, 0, len(details))
	for name := range details {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := []string{}
	for _, name := range names {
		if details[name] != nil && humanNestedDetail(failure.Code, name) {
			continue
		}
		if value, ok := humanScalar(details[name]); ok {
			parts = append(parts, name+"="+value)
		}
	}
	return strings.Join(parts, ", ")
}

func humanNestedDetail(code Code, name string) bool {
	for _, field := range failureCodeDefinitions[code].details {
		if field.name == name {
			return field.typeOf == detailObject || field.typeOf == detailObjects
		}
	}
	return false
}

func humanScalar(value any) (string, bool) {
	if value == nil {
		return "null", true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return fmt.Sprint(value), true
	case reflect.Slice, reflect.Array:
		parts := make([]string, 0, v.Len())
		for i := 0; i < v.Len(); i++ {
			item := v.Index(i).Interface()
			if item != nil {
				kind := reflect.ValueOf(item).Kind()
				if kind == reflect.Slice || kind == reflect.Array {
					return "", false
				}
			}
			part, ok := humanScalar(item)
			if !ok {
				return "", false
			}
			parts = append(parts, part)
		}
		return strings.Join(parts, ","), true
	}
	return "", false
}

func humanStrings(value any) []string {
	result := []string{}
	switch values := value.(type) {
	case []string:
		result = append(result, values...)
	case []any:
		for _, item := range values {
			if text, ok := item.(string); ok {
				result = append(result, text)
			}
		}
	}
	return result
}

func humanNext(failure Failure, operation, leaf string, hasInput bool) string {
	if strings.HasPrefix(string(failure.Code), "done-") || failure.Code == "github-unavailable" {
		return failure.NextAction
	}
	switch failure.Code {
	case CodeKeptArtifactUnavailable, CodeChecksNotConfigured, CodeCheckStillRunning, CodeChecksUnsatisfied, CodeTestPathsNotConfigured:
		return failure.NextAction
	case CodeTransitionNotPermitted:
		return failure.NextAction
	case CodeLaneNotSet:
		return "fid issue update " + fmt.Sprint(failure.Details["task_id"]) + " --lane <routine|standard|assured> --actor <actor>"
	case CodeHoldNotCurrent:
		return "fid next"
	case CodePolicyUnavailable, CodeDuplicateEntity, CodeMissingSequence:
		return failure.NextAction
	case CodeIssueNotFound:
		if operation == "issue.show" {
			return "fid issue list"
		}
	case CodeInvalidArgument:
		if hasInput {
			return "see " + leaf + " --help; template: " + leaf + " --example"
		}

	case CodeIdempotencyConflict:
		return "resend the original input, or use a new --idempotency-key"

	}
	return ""
}
