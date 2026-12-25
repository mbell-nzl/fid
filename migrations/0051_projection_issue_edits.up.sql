-- Dated edit facts derived from the journal, including legacy Events with no
-- activity row. The Event timestamp preserves its full recorded precision.
CREATE TABLE projection_issue_edits (
    issue_id TEXT NOT NULL REFERENCES issues(id),
    event_id TEXT NOT NULL,
    occurred_at TEXT NOT NULL,
    PRIMARY KEY (issue_id, event_id)
);
