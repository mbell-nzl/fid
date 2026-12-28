package journal

// Column domains copied from the accepted migration baseline. No per-Event
// schema introspection is performed. The contract test checks these against DDL.
var currentEventTables = map[string]currentTable{
	"automatic_merge_outcomes": currentTableColumns("id", "id:s intent_id:s outcome:s merge_commit:s actor:s at:s"),

	"automatic_merge_intents": currentTableColumns("id", "id:s task_id:s handoff_id:s head:s record_json:s"),
	"automatic_merge_clears":  currentTableColumns("id", "id:s stop_id:s actor:s reason:s at:s"),
	"epic_validation_changes": currentTableColumns("epic_id generation", "epic_id:s generation:i ordinal:i claim:s verifier:s recipe:s removed:b after_landing:s"),
	"epic_plan_acceptances":   currentTableColumns("issue_id", "issue_id:s decision_id:s"),
	"epic_validation_results": currentTableColumns("id", "id:s epic_id:s ordinal:i generation:i record_json:s"),
	"merge_holds":             currentTableColumns("id", "id:s task_id:s handoff_id:s actor:s reason:s at:s"),
	"usage_sessions":          currentTableColumns("id", "id:s task_id:s hold_id:s actor:s model:s role:s stream:s format:s input_digest:s parser_revision:s tool_version:s version_source:s uncached_input:i cache_read:i cache_write:i output:i reasoning:i total:i record_json:s recorded_at:s"),
	"review_posts":            currentTableColumns("id", "id:s task_id:s handoff_id:s pr:s url:s render_version:i digest:s posted_at:s"),
	"finding_responses":       currentTableColumns("id", "id:s finding_id:s deferred_task_id:s? record_json:s"),
	"ci_rework_returns":       currentTableColumns("id", "id:s task_id:s handoff_id:s hold_id:s record_json:s"),
	"default_conflicts":       currentTableColumns("id", "id:s task_id:s hold_id:s record_json:s"),
	"review_claims":           currentTableColumns("id", "id:s task_id:s handoff_id:s stream:s worktree_id:s worktree_root:s actor:s model:s since:s last_heartbeat_at:s expires_at:s ended_at:s? binding_json:s"),
	"completions":             currentTableColumns("id", "id:s task_id:s handoff_id:s merge_id:s record_json:s"),
	"finding_closures":        currentTableColumns("finding_id", "finding_id:s round_id:s? decision_id:s? disposition:s reason:s"),
	"review_rounds":           currentTableColumns("id", "id:s task_id:s handoff_id:s record_json:s"),
	"round_findings":          currentTableColumns("id", "id:s round_id:s record_json:s"),
	"merge_observations":      currentTableColumns("id", "id:s task_id:s handoff_id:s merge_commit:s record_json:s"),
	"ci_results":              currentTableColumns("id", "id:s task_id:s merge_id:s repository:s run_id:i attempt:i record_json:s"),
	"handoffs":                currentTableColumns("id", "id:s task_id:s hold_id:s policy_snapshot:i record_json:s"),
	"check_requests":          currentTableColumns("id", "id:s task_id:s hold_id:s actor:s names_json:s response_json:s?"),
	"check_starts":            currentTableColumns("id", "id:s request_id:s task_id:s name:s start_json:s"),
	"check_processes":         currentTableColumns("check_id", "check_id:s process_json:s"),
	"check_results":           currentTableColumns("check_id", "check_id:s result_json:s"),
	"check_files":             currentTableColumns("check_id path", "check_id:s path:s artifact_id:s? reason:s?"),
	"questions":               currentTableColumns("id", "id:s task_id:s hold_id:s text:s asker:s asked_at:s resolved_at:s? resolution:s? decision_id:s?"),
	"person_decisions":        currentTableColumns("id", "id:s kind:s actor:s subject_type:s subject_id:s reason:s binding_id:s decided_at:s binding_json:s?"),
	"policy_snapshots":        currentTableColumns("sequence", "sequence:i source_ref:s source_commit:s? digest:s effective_json:s"),
	"activity_log":            currentTableColumns("id", "id:s journal_event_id:s ref_type:s ref_id:s event:s details:s? actor:s? occurred_at:s?"),
	"holds":                   currentTableColumns("id", "id:s task_id:s worktree_id:s worktree_root:s actor:s model:s since:s expires_at:s replaces_hold_id:s? ended_at:s? end_reason:s? last_heartbeat_at:s? kept:b park_reason:s? rework_at:s?"),
	"idempotency_results":     currentTableColumns("operation_scope idempotency_key", "operation_scope:s idempotency_key:s request_digest:s result_entity_id:s result_event_id:s aggregate_sequence:i result_json:s created_at:s request_field_digests_json:s"),
	"referenced_artifacts":    currentTableColumns("id", "id:s digest:s media_type:s size_bytes:i retention_class:s availability:s location_policy:s created_at:s expires_at:s?"),
}
