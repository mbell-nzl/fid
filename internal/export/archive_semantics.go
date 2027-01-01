package export

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	migratesqlite "github.com/golang-migrate/migrate/v4/database/sqlite"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/journal"
	_ "modernc.org/sqlite"
)

// semanticValidator replays a bounded archive's already-integrity-checked
// Event lines against the trusted baseline (or a later installed migration).
// The manifest still selects the Event family profile. Historical projections
// are disposable; their journals must rebuild with the baseline. It never reads
// archive-supplied SQL or writes a project database.
type semanticValidator struct {
	conn         *sql.DB
	profile      int
	tables       map[string]semanticTable
	eventIDs     map[string]struct{}
	projectIDs   map[string]struct{}
	bootstrapID  string
	eventCount   int
	terminalHash string
	journalLine  int
}

type semanticTable struct {
	columns map[string]string
	primary map[string]struct{}
}

type semanticValidationError struct {
	Code string
	Err  error
}

func (err *semanticValidationError) Error() string { return err.Err.Error() }

func (err *semanticValidationError) Unwrap() error { return err.Err }

type semanticArtifact struct {
	ID           string
	Digest       string
	MediaType    string
	SizeBytes    int64
	Availability string
}

type archiveSemanticFacts struct {
	ProjectIDs        map[string]struct{}
	Sources           []json.RawMessage
	Artifacts         []semanticArtifact
	EventCount        int
	TerminalEventHash string
}

func newSemanticValidator(migrationsFS fs.FS, projectionSchema int) (*semanticValidator, error) {
	if projectionSchema < 19 || projectionSchema > fiddb.ActiveMigrationVersion {
		return nil, fmt.Errorf("semantic archive validation: unsupported projection schema %d", projectionSchema)
	}
	if migrationsFS == nil {
		return nil, fmt.Errorf("semantic archive validation: migrations filesystem is required")
	}
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, fmt.Errorf("semantic archive validation: open private projection: %w", err)
	}
	conn.SetMaxOpenConns(1)
	if _, err := conn.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("semantic archive validation: enable foreign keys: %w", err)
	}
	if _, err := conn.Exec(`PRAGMA recursive_triggers = ON`); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("semantic archive validation: enable recursive triggers: %w", err)
	}
	if err := migrateSemanticProjection(conn, migrationsFS, projectionSchema); err != nil {
		_ = conn.Close()
		return nil, err
	}
	tables, err := loadSemanticTables(conn)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	// Earlier archives containing epic runs also need the derived claim and
	// withdrawal order during replay. Keep their original Effect profile.
	if projectionSchema >= 56 && projectionSchema < 59 {
		if err := migrateSemanticProjection(conn, migrationsFS, 59); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	return &semanticValidator{
		conn:       conn,
		profile:    projectionSchema,
		tables:     tables,
		eventIDs:   make(map[string]struct{}),
		projectIDs: make(map[string]struct{}),
	}, nil
}

func migrateSemanticProjection(conn *sql.DB, migrationsFS fs.FS, projectionSchema int) error {
	if migrationsFS == nil {
		return fmt.Errorf("semantic archive validation: migrations filesystem is required")
	}
	driver, err := migratesqlite.WithInstance(conn, &migratesqlite.Config{})
	if err != nil {
		return fmt.Errorf("semantic archive validation: create migration driver: %w", err)
	}
	source, err := iofs.New(migrationsFS, ".")
	if err != nil {
		return fmt.Errorf("semantic archive validation: open trusted migration source: %w", err)
	}
	defer func() { _ = source.Close() }()
	migrator, err := migrate.NewWithInstance("trusted-migrations", source, "sqlite", driver)
	if err != nil {
		return fmt.Errorf("semantic archive validation: open trusted migrations: %w", err)
	}
	if err := migrator.Migrate(uint(max(projectionSchema, 46))); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("semantic archive validation: apply trusted migrations: %w", err)
	}
	return nil
}

func loadSemanticTables(conn *sql.DB) (map[string]semanticTable, error) {
	rows, err := conn.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT IN ('schema_migrations', 'projection_meta', 'projection_files', 'projection_validation', 'projection_event_ids', 'projection_aggregates', 'projection_dates', 'projection_issue_edits', 'projection_epic_work_order', 'projection_acceptance_changes') ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("semantic archive validation: list trusted tables: %w", err)
	}
	defer func() { _ = rows.Close() }()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("semantic archive validation: scan trusted table: %w", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("semantic archive validation: iterate trusted tables: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("semantic archive validation: close trusted table list: %w", err)
	}
	tables := make(map[string]semanticTable, len(names))
	for _, name := range names {
		columns, primary, err := loadSemanticColumns(conn, name)
		if err != nil {
			return nil, err
		}
		tables[name] = semanticTable{columns: columns, primary: primary}
	}
	return tables, nil
}

func loadSemanticColumns(conn *sql.DB, table string) (map[string]string, map[string]struct{}, error) {
	rows, err := conn.Query(`SELECT name, type, pk FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, nil, fmt.Errorf("semantic archive validation: list columns for %q: %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	columns := make(map[string]string)
	primary := make(map[string]struct{})
	for rows.Next() {
		var name, kind string
		var primaryKey int
		if err := rows.Scan(&name, &kind, &primaryKey); err != nil {
			return nil, nil, fmt.Errorf("semantic archive validation: scan column for %q: %w", table, err)
		}
		columns[name] = strings.ToUpper(kind)
		if primaryKey > 0 {
			primary[name] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("semantic archive validation: iterate columns for %q: %w", table, err)
	}
	return columns, primary, nil
}

func (validator *semanticValidator) close() error {
	if validator == nil || validator.conn == nil {
		return nil
	}
	err := validator.conn.Close()
	validator.conn = nil
	return err
}

func (validator *semanticValidator) accept(raw []byte) error {
	if validator == nil || validator.conn == nil {
		return fmt.Errorf("semantic archive validation: validator is closed")
	}
	var event journal.Event
	if err := event.UnmarshalJSON(raw); err != nil {
		return semanticFailure("effect-invalid", "decode Event", err)
	}
	if err := journal.ValidateEventSupport(event); err != nil {
		return semanticFailure("schema-unsupported", "validate Event support", err)
	}
	if _, exists := validator.eventIDs[event.EventID]; exists {
		return semanticFailure("effect-invalid", fmt.Sprintf("duplicate Event ID %q", event.EventID), nil)
	}
	if err := validator.validateEvent(event); err != nil {
		return semanticFailure("effect-invalid", "validate Event family", err)
	}
	// Every family's Effect grammar is the journal's own. The journal's other
	// admission rules run when the Event is applied below, as on live append
	// and replay.
	if err := journal.ValidateEventGrammar(event); err != nil {
		return semanticFailure("effect-invalid", "validate Event family", err)
	}
	if event.EventType == "project.initialized" {
		if validator.bootstrapID != "" {
			return semanticFailure("effect-invalid", "validate project bootstrap", fmt.Errorf("event %q repeats project initialization", event.EventID))
		}
		validator.bootstrapID = event.Aggregate.ID
		validator.projectIDs[event.Aggregate.ID] = struct{}{}
	}
	if event.Repository != nil && event.Repository.ProjectID != validator.bootstrapID {
		return semanticFailure("reference-invalid", "validate repository project identity", fmt.Errorf("event %q repository project %q does not match initialized project %q", event.EventID, event.Repository.ProjectID, validator.bootstrapID))
	}
	if err := validator.validateEffects(event); err != nil {
		return semanticFailure("effect-invalid", "validate Event Effects", err)
	}
	if err := validator.validateReferences(event); err != nil {
		return semanticFailure("reference-invalid", "validate Event references", err)
	}
	hash, err := journal.HashEvent(event)
	if err != nil {
		return fmt.Errorf("semantic archive validation: hash Event %q: %w", event.EventID, err)
	}
	validator.journalLine++
	if err := journal.ProjectEvent(validator.conn, journal.ProjectionInput{
		Event: event, EventHash: hash, File: "archive", Line: validator.journalLine, Offset: int64(validator.journalLine),
	}); err != nil {
		return semanticFailure("reference-invalid", fmt.Sprintf("apply Event %q", event.EventID), err)
	}
	validator.eventIDs[event.EventID] = struct{}{}
	if event.Repository != nil && event.Repository.ProjectID != "" {
		validator.projectIDs[event.Repository.ProjectID] = struct{}{}
	}
	validator.eventCount++
	validator.terminalHash = hash
	return nil
}

func semanticFailure(code, operation string, err error) error {
	if err == nil {
		err = errors.New(operation)
	} else {
		err = fmt.Errorf("%s: %w", operation, err)
	}
	return &semanticValidationError{Code: code, Err: fmt.Errorf("semantic archive validation: %w", err)}
}

func (validator *semanticValidator) finish() (archiveSemanticFacts, error) {
	if validator == nil || validator.conn == nil {
		return archiveSemanticFacts{}, fmt.Errorf("semantic archive validation: validator is closed")
	}
	artifacts, err := semanticArtifacts(validator.conn)
	if err != nil {
		return archiveSemanticFacts{}, err
	}
	return archiveSemanticFacts{
		ProjectIDs:        cloneSemanticIDs(validator.projectIDs),
		Sources:           []json.RawMessage{},
		Artifacts:         artifacts,
		EventCount:        validator.eventCount,
		TerminalEventHash: validator.terminalHash,
	}, nil
}

func cloneSemanticIDs(ids map[string]struct{}) map[string]struct{} {
	cloned := make(map[string]struct{}, len(ids))
	for id := range ids {
		cloned[id] = struct{}{}
	}
	return cloned
}

func semanticArtifacts(conn *sql.DB) ([]semanticArtifact, error) {
	rows, err := conn.Query(`SELECT id, digest, media_type, size_bytes, availability FROM referenced_artifacts ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("semantic archive validation: read Artifacts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	artifacts := []semanticArtifact{}
	for rows.Next() {
		var artifact semanticArtifact
		if err := rows.Scan(&artifact.ID, &artifact.Digest, &artifact.MediaType, &artifact.SizeBytes, &artifact.Availability); err != nil {
			return nil, fmt.Errorf("semantic archive validation: scan Artifact: %w", err)
		}
		artifacts = append(artifacts, artifact)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("semantic archive validation: iterate Artifacts: %w", err)
	}
	return artifacts, nil
}

func (validator *semanticValidator) validateEvent(event journal.Event) error {
	if event.EventSchema != journal.EventSchemaV2 {
		return fmt.Errorf("semantic archive validation: Event %q has unsupported schema %d for projection schema %d", event.EventID, event.EventSchema, validator.profile)
	}
	if validator.profile < semanticFirstProfile[event.EventType] {
		return fmt.Errorf("semantic archive validation: Event %q has unsupported type %q", event.EventID, event.EventType)
	}
	if validator.profile < 65 && (event.EventType == "epic.validation.pass" || event.EventType == "epic.validation.verify") {
		for _, effect := range event.Effects {
			var raw string
			switch effect.Table {
			case "epic_validation_results":
				raw, _ = effect.Values["record_json"].(string)
			case "idempotency_results":
				raw, _ = effect.Values["result_json"].(string)
			default:
				continue
			}
			// Both Pass and Result use the same top-level landing binding.
			var evidence epicplan.Pass
			if err := json.Unmarshal([]byte(raw), &evidence); err != nil {
				return err
			}
			if evidence.Landing != nil {
				return fmt.Errorf("semantic archive validation: landing validation evidence requires projection schema 65")
			}
		}
	}
	if validator.profile < 66 {
		if err := requireLandingReviewProfile(event); err != nil {
			return err
		}
	}
	return nil
}

// Earlier archive profiles retain their event grammar for explicit refusal
// of obsolete rehearsal records. The new receipt shapes require schema 66.
func requireLandingReviewProfile(event journal.Event) error {
	for _, effect := range event.Effects {
		raw, _ := effect.Values["record_json"].(string)
		switch effect.Table {
		case "epic_landing_reviews":
			var r epicreview.Record
			if err := json.Unmarshal([]byte(raw), &r); err != nil {
				return err
			}
			if r.Evidence != nil {
				return fmt.Errorf("semantic archive validation: whole-epic review evidence requires projection schema 66")
			}
		case "epic_landing_evidence":
			var r epiclanding.Record
			if err := json.Unmarshal([]byte(raw), &r); err != nil {
				return err
			}
			if r.Requirements != nil {
				return fmt.Errorf("semantic archive validation: landing CI review requirements require projection schema 66")
			}
		}
	}
	return nil
}

// validateEffects checks each Effect against the trusted projection schema.
// The family's Effect grammar is the journal's (ValidateEventGrammar).
func (validator *semanticValidator) validateEffects(event journal.Event) error {
	if err := journal.ValidateEventUpdates(event); err != nil {
		return err
	}
	for index, effect := range event.Effects {
		table, found := validator.tables[effect.Table]
		if !found {
			return fmt.Errorf("semantic archive validation: Event %q Effect %d uses unavailable table %q", event.EventID, index+1, effect.Table)
		}
		if err := validateSemanticMap(effect.Table, table, effect.PK, true); err != nil {
			return fmt.Errorf("semantic archive validation: Event %q Effect %d primary key: %w", event.EventID, index+1, err)
		}
		for name, values := range map[string]map[string]any{"values": effect.Values, "prior": effect.Prior, "preconditions": effect.Preconditions} {
			if err := validateSemanticMap(effect.Table, table, values, false); err != nil {
				return fmt.Errorf("semantic archive validation: Event %q Effect %d %s: %w", event.EventID, index+1, name, err)
			}
		}
		if created, found := effect.Values["created_event_id"]; found && created != event.EventID {
			return fmt.Errorf("event %q Effect %d created_event_id does not match Event identity", event.EventID, index+1)
		}
	}
	return nil
}
