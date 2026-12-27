-- Derived from the journal: a hand-off's lane raise is progress, not a plan edit.
CREATE TABLE projection_planned_lanes (
    issue_id TEXT PRIMARY KEY REFERENCES issues(id),
    lane TEXT NOT NULL
);

-- A task filed under an approved plan is a candidate for the exception.
-- Its first qualifying link freezes the plan and target. Retain both facts
-- after either task closes and after subsequent link or plan edits.
CREATE TABLE epic_blocker_exceptions (
    issue_id TEXT PRIMARY KEY REFERENCES issues(id),
    decision_id TEXT NOT NULL REFERENCES person_decisions(id),
    created_event_id TEXT NOT NULL,
    target_id TEXT REFERENCES issues(id),
    link_event_id TEXT,
    plan_json TEXT,
    CHECK ((target_id IS NULL AND link_event_id IS NULL AND plan_json IS NULL) OR
           (target_id IS NOT NULL AND link_event_id IS NOT NULL AND plan_json IS NOT NULL))
);

-- The first qualifying Event for an already-started historical blocker
-- preserves continuation without granting a new full-plan exception.
CREATE TABLE projection_legacy_blocker_continuations (
    issue_id TEXT PRIMARY KEY REFERENCES issues(id),
    decision_id TEXT NOT NULL REFERENCES person_decisions(id),
    qualification_event_id TEXT NOT NULL
);
