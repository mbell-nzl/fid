-- A derived order shared by builder claims and epic withdrawals. Timestamps
-- cannot establish journal order when a clock goes backwards or two Events
-- occur in the same second. A rebuild populates this index from the journal.
CREATE TABLE projection_epic_work_order (
 sequence INTEGER PRIMARY KEY,
 kind TEXT NOT NULL CHECK (kind IN ('claim', 'withdrawal')),
 entity_id TEXT NOT NULL,
 UNIQUE (kind, entity_id)
);
CREATE TRIGGER project_epic_work_claim AFTER INSERT ON holds
BEGIN
 INSERT INTO projection_epic_work_order(kind, entity_id) VALUES ('claim', NEW.id);
END;
CREATE TRIGGER project_epic_work_withdrawal AFTER INSERT ON epic_run_withdrawals
BEGIN
 INSERT INTO projection_epic_work_order(kind, entity_id) VALUES ('withdrawal', NEW.epic_run_id);
END;
