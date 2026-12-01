package bootstrap

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/journal"
)

type InitOptions struct {
	// Clock is injectable for disposable fixtures; nil uses the real clock.
	Clock         func() time.Time
	WorkspaceRoot string
	MigrationsFS  fs.FS
	Prefix        string
}

type InitResult struct {
	ProjectID   string
	Prefix      string
	JournalPath string
	EventID     string
	OccurredAt  time.Time
	SeededRoles []string
}

type initStage string

const (
	initStageValidated         initStage = "validated"
	initStageStaged            initStage = "staged"
	initStageSchemaInitialized initStage = "schema-initialized"
	initStageGenesisAppended   initStage = "genesis-appended"
	initStageRebuilt           initStage = "rebuilt"
	initStageCompared          initStage = "compared"
	initStageSynced            initStage = "synced"
	initStageActivated         initStage = "activated"
)

type initHooks struct {
	before func(initStage) error
}

type initPlan struct {
	workspaceRoot string
	targetPaths   config.WorkspacePaths
	projectConfig config.ProjectConfig
	prefix        string
	explicit      bool
	migrationsFS  fs.FS
	clock         func() time.Time
}

type AlreadyInitializedError struct {
	Path string
}

func (err *AlreadyInitializedError) Error() string {
	if err == nil {
		return "<nil>"
	}
	return fmt.Sprintf("%s already exists", err.Path)
}

func InitializeWorkspace(options InitOptions) (InitResult, error) {
	return initializeWorkspaceWithHooks(options, initHooks{})
}

func initializeWorkspaceWithHooks(options InitOptions, hooks initHooks) (InitResult, error) {
	plan, err := prepareInitialization(options)
	if err != nil {
		return InitResult{}, err
	}
	if err := runInitHook(hooks, initStageValidated); err != nil {
		return InitResult{}, err
	}

	stagingRoot, stagedLedger, err := config.NewLedgerStaging(plan.targetPaths.WorkspaceDir)
	if err != nil {
		return InitResult{}, err
	}
	activated := false
	defer func() {
		if !activated {
			_ = os.RemoveAll(stagingRoot)
		}
	}()

	stagePaths, err := stageWorkspace(stagedLedger, plan.projectConfig, hooks)
	if err != nil {
		return InitResult{}, err
	}
	result, err := initializeStagedWorkspace(stagedLedger, stagePaths.DatabasePath, plan, hooks)
	if err != nil {
		return InitResult{}, err
	}
	if err := verifyStagedRebuild(stagedLedger, stagePaths.DatabasePath, plan.migrationsFS, hooks); err != nil {
		return InitResult{}, err
	}
	if err := syncStagedWorkspace(stagePaths.WorkspaceDir); err != nil {
		return InitResult{}, err
	}
	if err := runInitHook(hooks, initStageSynced); err != nil {
		return InitResult{}, err
	}
	if err := runInitHook(hooks, initStageActivated); err != nil {
		return InitResult{}, err
	}
	if err := config.EnsureProjectIdentity(plan.workspaceRoot, plan.projectConfig.ProjectID); err != nil {
		return InitResult{}, err
	}
	if err := activateStagedWorkspace(stagePaths.WorkspaceDir, plan.targetPaths.WorkspaceDir); err != nil {
		return InitResult{}, err
	}
	activated = true
	if err := finishActivation(stagingRoot, filepath.Dir(plan.targetPaths.WorkspaceDir)); err != nil {
		return InitResult{}, err
	}
	result.ProjectID = plan.projectConfig.ProjectID
	return result, nil
}

func prepareInitialization(options InitOptions) (initPlan, error) {
	if strings.TrimSpace(options.WorkspaceRoot) == "" {
		return initPlan{}, fmt.Errorf("initialize workspace: workspace root is required")
	}
	if options.MigrationsFS == nil {
		return initPlan{}, fmt.Errorf("initialize workspace: migrations dir is required")
	}
	workspaceRoot, err := filepath.Abs(options.WorkspaceRoot)
	if err != nil {
		return initPlan{}, fmt.Errorf("resolve workspace root: %w", err)
	}
	if info, err := os.Stat(workspaceRoot); err != nil || !info.IsDir() {
		if err != nil {
			return initPlan{}, fmt.Errorf("stat workspace root %q: %w", workspaceRoot, err)
		}
		return initPlan{}, fmt.Errorf("workspace root %q is not a directory", workspaceRoot)
	}
	targetPaths := config.WorkspacePathsForRoot(workspaceRoot)
	if _, err := os.Stat(targetPaths.WorkspaceDir); err == nil {
		return initPlan{}, &AlreadyInitializedError{Path: targetPaths.WorkspaceDir}
	} else if !os.IsNotExist(err) {
		return initPlan{}, fmt.Errorf("stat workspace dir %q: %w", targetPaths.WorkspaceDir, err)
	}
	prefix := options.Prefix
	explicit := strings.TrimSpace(options.Prefix) != ""
	if strings.TrimSpace(prefix) == "" {
		prefix = "FID"
	}
	projectConfig, err := config.NewDefaultProjectConfig(prefix)
	if err != nil {
		return initPlan{}, err
	}
	id, err := config.ReadProjectIdentity(workspaceRoot)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return initPlan{}, err
	}
	if err == nil {
		projectConfig.ProjectID = id
	}
	return initPlan{workspaceRoot, targetPaths, projectConfig, prefix, explicit, options.MigrationsFS, options.Clock}, nil
}

func stageWorkspace(stagedLedger string, projectConfig config.ProjectConfig, hooks initHooks) (config.WorkspacePaths, error) {
	stagePaths, err := config.WriteLedgerFiles(stagedLedger, projectConfig)
	if err != nil {
		return config.WorkspacePaths{}, err
	}
	if err := os.Mkdir(filepath.Join(stagePaths.WorkspaceDir, projectConfig.ArtifactRoot), 0o755); err != nil {
		return config.WorkspacePaths{}, fmt.Errorf("create artifacts directory: %w", err)
	}
	if err := runInitHook(hooks, initStageStaged); err != nil {
		return config.WorkspacePaths{}, err
	}
	return stagePaths, nil
}

func initializeStagedWorkspace(stagedLedger, databasePath string, plan initPlan, hooks initHooks) (InitResult, error) {
	if err := fiddb.MigrateUp(databasePath, plan.migrationsFS); err != nil {
		return InitResult{}, err
	}
	if err := runInitHook(hooks, initStageSchemaInitialized); err != nil {
		return InitResult{}, err
	}
	result, err := initializeJournaledState(stagedLedger, databasePath, plan.targetPaths.JournalDir, plan.projectConfig.ProjectID, plan.prefix, plan.clock)
	if err != nil {
		return InitResult{}, err
	}
	if err := runInitHook(hooks, initStageGenesisAppended); err != nil {
		return InitResult{}, err
	}
	return result, nil
}

func verifyStagedRebuild(stagedLedger, databasePath string, migrationsFS fs.FS, hooks initHooks) error {
	beforeRebuild, err := os.ReadFile(databasePath)
	if err != nil {
		return fmt.Errorf("read staged projection before rebuild: %w", err)
	}
	if _, err := journal.RebuildLedger(stagedLedger, migrationsFS); err != nil {
		return fmt.Errorf("rebuild staged projection: %w", err)
	}
	if err := runInitHook(hooks, initStageRebuilt); err != nil {
		return err
	}
	afterRebuild, err := os.ReadFile(databasePath)
	if err != nil {
		return fmt.Errorf("read staged projection after rebuild: %w", err)
	}
	if !bytes.Equal(beforeRebuild, afterRebuild) {
		return fmt.Errorf("verify staged rebuild: projection bytes differ")
	}
	return runInitHook(hooks, initStageCompared)
}

func finishActivation(stagingRoot, commonDir string) error {
	if err := os.Remove(stagingRoot); err != nil {
		return fmt.Errorf("remove empty staging directory: %w", err)
	}
	if err := syncPath(commonDir); err != nil {
		return fmt.Errorf("sync git common directory: %w", err)
	}
	return nil
}

func runInitHook(hooks initHooks, stage initStage) error {
	if hooks.before == nil {
		return nil
	}
	if err := hooks.before(stage); err != nil {
		return fmt.Errorf("initialize stage %s: %w", stage, err)
	}
	return nil
}

func activateStagedWorkspace(stagedWorkspace, target string) error {
	if _, err := os.Lstat(target); err == nil {
		return &AlreadyInitializedError{Path: target}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect activation target %q: %w", target, err)
	}
	if err := os.Rename(stagedWorkspace, target); err != nil {
		return fmt.Errorf("activate staged workspace: %w", err)
	}
	return nil
}

func syncStagedWorkspace(workspaceDir string) error {
	var directories []string
	err := filepath.WalkDir(workspaceDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			directories = append(directories, path)
			return nil
		}
		return syncPath(path)
	})
	if err != nil {
		return fmt.Errorf("sync staged workspace: %w", err)
	}
	for index := len(directories) - 1; index >= 0; index-- {
		if err := syncPath(directories[index]); err != nil {
			return fmt.Errorf("sync staged workspace: %w", err)
		}
	}
	return nil
}

func syncPath(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open for sync %q: %w", path, err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync %q: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close synced path %q: %w", path, err)
	}
	return nil
}

func DefaultPrefix(workspaceRoot string) string {
	return strings.ToUpper(filepath.Base(workspaceRoot))
}

// initializeJournaledState appends and projects the genesis Event in the
// staged ledger at stagedLedger. The result names the journal file by its
// absolute path under targetJournalDir, where it lives once activated.
func initializeJournaledState(stagedLedger, dbPath, targetJournalDir, projectID, prefix string, clock func() time.Time) (InitResult, error) {
	var result InitResult
	err := journal.WithLedgerLock(stagedLedger, journal.LockOwner{Command: "fid init"}, func(lock *journal.WriteLock) error {
		event := BuildProjectInitializedEvent(projectID)
		if clock != nil {
			event.OccurredAt = clock().UTC()
		}
		appended, err := journal.AppendEvent(lock, event)
		if err != nil {
			return err
		}

		eventHash, err := journal.HashEvent(appended)
		if err != nil {
			return fmt.Errorf("hash bootstrap event %q: %w", appended.EventID, err)
		}

		journalFile := appended.OccurredAt.UTC().Format("2006-01-02") + ".jsonl"
		journalPath := filepath.Join(stagedLedger, config.JournalDirName, journalFile)
		info, err := os.Stat(journalPath)
		if err != nil {
			return fmt.Errorf("stat bootstrap journal %q: %w", journalPath, err)
		}

		conn, err := fiddb.Open(dbPath)
		if err != nil {
			return err
		}
		defer closeBootstrapDB(conn)

		if err := journal.ProjectEvent(conn, journal.ProjectionInput{
			Event:     appended,
			EventHash: eventHash,
			File:      journalFile,
			Line:      1,
			Offset:    info.Size(),
		}); err != nil {
			return err
		}

		result = InitResult{
			Prefix:      prefix,
			JournalPath: filepath.ToSlash(filepath.Join(targetJournalDir, journalFile)),
			EventID:     appended.EventID,
			OccurredAt:  appended.OccurredAt.UTC(),
		}
		return nil
	})
	if err != nil {
		return InitResult{}, err
	}

	return result, nil
}

func BuildProjectInitializedEvent(projectID string) journal.Event {
	return journal.Event{
		EventSchema: journal.EventSchemaV2,
		EventType:   "project.initialized",
		ActorV2: journal.EventActor{
			ActorID:       "fid-bootstrap",
			ActorType:     "service",
			Producer:      "fid",
			ProvenanceRef: "fid:init",
		},
		Aggregate:   journal.Aggregate{ID: projectID, Sequence: 1, Type: "project"},
		CommandName: "project.init",
		Effects:     []journal.Effect{},
	}
}

func closeBootstrapDB(conn *sql.DB) {
	_ = conn.Close()
}
