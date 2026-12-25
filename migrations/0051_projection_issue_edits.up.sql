-- Edit classifications derived from the journal, including legacy Events with
-- no activity row. A null date identifies current activity whose authoritative
-- Event made no qualifying edit. Recorded dates preserve full precision.
CREATE TABLE projection_issue_edits (
    issue_id TEXT NOT NULL REFERENCES issues(id),
    event_id TEXT NOT NULL,
    occurred_at TEXT,
    PRIMARY KEY (issue_id, event_id)
);

CREATE INDEX idx_issue_edit_activity ON activity_log(ref_id)
    WHERE ref_type = 'issue' AND occurred_at IS NOT NULL
      AND event IN ('issue-updated', 'issue_updated', 'ac-added', 'ac_added');
