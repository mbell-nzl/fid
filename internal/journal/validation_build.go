package journal

import (
	"database/sql"
	"fmt"
	"runtime/debug"
)

type validationBuild struct {
	Revision string
	Modified bool
}

func currentValidationBuild() validationBuild {
	var build validationBuild
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				build.Revision = setting.Value
			case "vcs.modified":
				build.Modified = setting.Value == "true"
			}
		}
	}
	return build
}

func needsJournalValidation(conn *sql.DB, build validationBuild) (bool, error) {
	var stored validationBuild
	err := conn.QueryRow(`SELECT vcs_revision,vcs_modified FROM projection_validation WHERE key='default'`).Scan(&stored.Revision, &stored.Modified)
	if err == sql.ErrNoRows {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("read journal validation build: %w", err)
	}
	return build.Revision == "" || stored != build, nil
}

func recordJournalValidation(executor fiddbExecutor, build validationBuild) error {
	_, err := executor.Exec(`INSERT INTO projection_validation (key,vcs_revision,vcs_modified) VALUES ('default',?,?) ON CONFLICT(key) DO UPDATE SET vcs_revision=excluded.vcs_revision,vcs_modified=excluded.vcs_modified`, build.Revision, build.Modified)
	if err != nil {
		return fmt.Errorf("record journal validation build: %w", err)
	}
	return nil
}

type fiddbExecutor interface {
	Exec(string, ...any) (sql.Result, error)
}
