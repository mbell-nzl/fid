package journal

import (
	"database/sql"
	"fmt"
	"os"
	"runtime/debug"
	"sync"
)

type validationBuild struct {
	Revision string
	Modified bool
}

// An unversioned binary cannot trust a previous process's empty build record.
// Remember full validation only for this process and this installed DB inode;
// replacing the projection invalidates the memory automatically.
var unversionedValidations sync.Map

func rememberUnversionedValidation(path string) {
	if info, err := os.Stat(path); err == nil {
		unversionedValidations.Store(path, info)
	}
}

func unversionedValidationKnown(path string) bool {
	stored, ok := unversionedValidations.Load(path)
	if !ok {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && os.SameFile(info, stored.(os.FileInfo))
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

// ValidateProjectionBuild checks init's local bookkeeping independently of
// canonical row equality. Missing VCS information is allowed, but the row must
// still exactly describe this build and must exist.
func ValidateProjectionBuild(conn *sql.DB) error {
	var stored validationBuild
	err := conn.QueryRow(`SELECT vcs_revision,vcs_modified FROM projection_validation WHERE key='default'`).Scan(&stored.Revision, &stored.Modified)
	if err != nil {
		return fmt.Errorf("validate projection validation build: %w", err)
	}
	if stored != currentValidationBuild() {
		return fmt.Errorf("projection validation build differs from this fid")
	}
	return nil
}

func recordJournalValidation(executor fiddbExecutor, build validationBuild) error {
	_, err := executor.Exec(`INSERT INTO projection_validation (key,vcs_revision,vcs_modified) VALUES ('default',?,?) ON CONFLICT(key) DO UPDATE SET vcs_revision=excluded.vcs_revision,vcs_modified=excluded.vcs_modified`, build.Revision, build.Modified)
	if err != nil {
		return fmt.Errorf("record journal validation build: %w", err)
	}
	if conn, ok := executor.(*sql.DB); ok && build.Revision == "" {
		var seq int
		var name, path string
		if err := conn.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
			return fmt.Errorf("find validated projection: %w", err)
		}
		rememberUnversionedValidation(path)
	}
	return nil
}

type fiddbExecutor interface {
	Exec(string, ...any) (sql.Result, error)
}
