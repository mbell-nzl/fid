-- The journal's application order determines which criteria changed after a
-- single-task acceptance, irrespective of wall-clock time or issue revision.
-- Keep each decision and its changed criteria even after a later acceptance.
CREATE TABLE projection_acceptance_changes (
 decision_id TEXT NOT NULL REFERENCES person_decisions(id),
 criterion_id TEXT NOT NULL,
 criterion_text TEXT NOT NULL,
 PRIMARY KEY (decision_id, criterion_id)
);

CREATE INDEX idx_single_acceptance_subject ON person_decisions(subject_id) WHERE kind='accept';

CREATE TRIGGER project_acceptance_criterion_added AFTER INSERT ON acceptance_criteria
BEGIN
 INSERT INTO projection_acceptance_changes(decision_id, criterion_id, criterion_text)
 SELECT id, NEW.id, NEW.text FROM person_decisions
 WHERE kind='accept' AND subject_id=NEW.issue_id ORDER BY rowid DESC LIMIT 1
 ON CONFLICT(decision_id, criterion_id) DO UPDATE SET criterion_text=excluded.criterion_text;
END;

CREATE TRIGGER project_acceptance_criterion_edited AFTER UPDATE ON acceptance_criteria
WHEN OLD.text != NEW.text OR OLD.ordinal != NEW.ordinal
BEGIN
 INSERT INTO projection_acceptance_changes(decision_id, criterion_id, criterion_text)
 SELECT id, NEW.id, NEW.text FROM person_decisions
 WHERE kind='accept' AND subject_id=NEW.issue_id ORDER BY rowid DESC LIMIT 1
 ON CONFLICT(decision_id, criterion_id) DO UPDATE SET criterion_text=excluded.criterion_text;
END;

CREATE TRIGGER project_acceptance_criterion_removed AFTER DELETE ON acceptance_criteria
BEGIN
 INSERT INTO projection_acceptance_changes(decision_id, criterion_id, criterion_text)
 SELECT id, OLD.id, OLD.text FROM person_decisions
 WHERE kind='accept' AND subject_id=OLD.issue_id ORDER BY rowid DESC LIMIT 1
 ON CONFLICT(decision_id, criterion_id) DO UPDATE SET criterion_text=excluded.criterion_text;
END;
