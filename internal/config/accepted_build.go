package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
)

const acceptedBuildFileName = "accepted-build.json"

// BuildAccessError means fid cannot establish that its build may access a
// protected ledger or write its backup. No ledger or backup work may follow.
type BuildAccessError struct {
	Reason  string
	Message string
	Detail  string
}

func (err *BuildAccessError) Error() string {
	return err.Message + ": " + err.Detail
}

// AcceptedBuilds is the local installation record, including one rollback build.
type AcceptedBuilds struct {
	Current         string   `json:"current"`
	Previous        string   `json:"previous"`
	CurrentDigest   string   `json:"current_digest"`
	PreviousDigest  string   `json:"previous_digest"`
	Ledgers         []string `json:"ledgers"`
	BackupFolders   []string `json:"backup_folders"`
	LinkedLocations []string `json:"linked_locations,omitempty"`

	// Set only while checking an unaccepted build, when some protected
	// locations could not be inspected for new aliases.
	inaccessible error
}

type buildStamp struct {
	revision string
	modified string
	digest   string
}

func currentBuildStamp() buildStamp {
	info, _ := debug.ReadBuildInfo()
	var stamp buildStamp
	if info != nil {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				stamp.revision = setting.Value
			case "vcs.modified":
				stamp.modified = setting.Value
			}
		}
	}
	return stamp
}

func validCommit(commit string) bool {
	return (len(commit) == 40 || len(commit) == 64) && strings.Trim(commit, "0123456789abcdef") == ""
}

func (stamp buildStamp) clean() bool {
	return validCommit(stamp.revision) && stamp.modified == "false"
}

func (stamp buildStamp) description() string {
	description := stamp.commitDescription()
	if stamp.digest != "" {
		description += " (" + stamp.digest + ")"
	}
	return description
}

func (stamp buildStamp) commitDescription() string {
	if !validCommit(stamp.revision) {
		return "unstamped"
	}
	switch stamp.modified {
	case "false":
		return stamp.revision
	case "true":
		return stamp.revision + " (modified)"
	default:
		return stamp.revision + " (unknown modification status)"
	}
}

func acceptedBuildPath(getenv func(string) string) (string, error) {
	path, err := UserConfigPathFrom(getenv)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), acceptedBuildFileName), nil
}

// CheckBuildAccess checks the shared ledger location (or a path within it)
// and, for a backup write, the project ID naming the folder in the backup
// repository. A missing acceptance record means no protection is configured.
func CheckBuildAccess(getenv func(string) string, ledger, backupFolder string) error {
	return checkBuildAccess(getenv, currentBuildStamp(), ledger, backupFolder)
}

func checkBuildAccess(getenv func(string) string, stamp buildStamp, ledger, backupFolder string) error {
	record, err := unacceptedProtection(getenv, &stamp)
	if err != nil || len(record.Ledgers) == 0 {
		return err
	}
	if ledger != "" {
		if _, err := record.checkPathWithLinkedProtection(stamp, ledger); err != nil {
			return err
		}
	}
	if backupFolder != "" && slices.Contains(record.BackupFolders, backupFolder) {
		return record.refusal(stamp, "protected backup folder "+backupFolder)
	}
	return nil
}

// An accepted build, or a settings file with no protected projects, needs
// no path inspection. Read the acceptance only once per guard.
func unacceptedProtection(getenv func(string) string, stamp *buildStamp) (AcceptedBuilds, error) {
	path, err := acceptedBuildPath(getenv)
	if err != nil {
		return AcceptedBuilds{}, unavailableAcceptance(err)
	}
	record, err := readAcceptedBuilds(path)
	if err != nil {
		return AcceptedBuilds{}, unavailableAcceptance(err)
	}
	if len(record.Ledgers) == 0 {
		return record, nil
	}
	if err := stamp.identify(); err != nil {
		return AcceptedBuilds{}, err
	}
	if stamp.digest == record.CurrentDigest || stamp.digest == record.PreviousDigest {
		return AcceptedBuilds{}, nil
	}
	return record, nil
}

func (record AcceptedBuilds) checkPathAccess(stamp buildStamp, path string) (string, error) {
	canonical, err := record.checkPathLocation(stamp, path)
	if err != nil {
		return "", err
	}
	return canonical, record.checkHardLink(stamp, canonical)
}

func (record AcceptedBuilds) checkPathLocation(stamp buildStamp, path string) (string, error) {
	path, err := absoluteRawPath(path)
	if err != nil {
		return "", unavailableAcceptance(err)
	}
	parentResolved, err := ledgerPathWithResolvedParent(path)
	if err != nil {
		return "", unavailableAcceptance(err)
	}
	if protected := record.overlappingLedger(parentResolved); protected != "" {
		return "", record.refusal(stamp, "protected ledger "+protected)
	}
	canonical, err := canonicalLedgerPath(parentResolved)
	if err != nil {
		return "", unavailableAcceptance(err)
	}
	if protected := record.overlappingLedger(canonical); protected != "" {
		return "", record.refusal(stamp, "protected ledger "+protected)
	}
	// A linked candidate may refer to a newly linked protected member
	// which cannot be inspected. Ordinary independent paths need no such
	// proof. A file with multiple hard links is checked separately.
	if record.inaccessible != nil && canonical != filepath.Clean(path) {
		return "", unavailableAcceptance(record.inaccessible)
	}
	return canonical, nil
}

// Explicit paths can name files inside a protected location. A path that
// contains a protected location is unsafe as well: creating or replacing a
// ledger there could create a currently dangling protected member.
func (record AcceptedBuilds) overlappingLedger(path string) string {
	for _, ledger := range record.Ledgers {
		if containsPath(ledger, path) || containsPath(path, ledger) {
			return ledger
		}
	}
	return ""
}

func containsPath(base, path string) bool {
	relative, err := filepath.Rel(base, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func unavailableAcceptance(cause error) error {
	return &BuildAccessError{Reason: "accepted-build-unavailable", Message: "cannot check accepted fid builds", Detail: cause.Error()}
}

func (record AcceptedBuilds) refusal(stamp buildStamp, resource string) error {
	accepted := record.Current + " (" + record.CurrentDigest + ")"
	if record.Previous != "" {
		accepted += " or previous build " + record.Previous + " (" + record.PreviousDigest + ")"
	}
	return &BuildAccessError{
		Reason:  "unaccepted-build",
		Message: fmt.Sprintf("fid build %s is refused. Use accepted build %s", stamp.description(), accepted),
		Detail:  resource,
	}
}

func readAcceptedBuilds(path string) (AcceptedBuilds, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return AcceptedBuilds{Ledgers: []string{}, BackupFolders: []string{}}, nil
	}
	if err != nil {
		return AcceptedBuilds{}, fmt.Errorf("inspect acceptance %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return AcceptedBuilds{}, fmt.Errorf("read acceptance %q: expected a regular file", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return AcceptedBuilds{}, fmt.Errorf("read acceptance %q: %w", path, err)
	}
	var record AcceptedBuilds
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil {
		return AcceptedBuilds{}, fmt.Errorf("decode acceptance %q: %w", path, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return AcceptedBuilds{}, fmt.Errorf("decode acceptance %q: expected a single record", path)
	}
	if err := record.validate(); err != nil {
		return AcceptedBuilds{}, fmt.Errorf("invalid acceptance %q: %w", path, err)
	}
	return record, nil
}

func (record AcceptedBuilds) validate() error {
	if !validCommit(record.Current) || record.Previous != "" && !validCommit(record.Previous) {
		return fmt.Errorf("invalid accepted commit")
	}
	if !validBuildDigest(record.CurrentDigest) || (record.Previous == "" && record.PreviousDigest != "") ||
		(record.Previous != "" && !validBuildDigest(record.PreviousDigest)) {
		return fmt.Errorf("invalid accepted executable digest")
	}
	if record.Ledgers == nil || record.BackupFolders == nil {
		return fmt.Errorf("protected ledger and backup folder lists are required")
	}
	if (len(record.Ledgers) == 0) != (len(record.BackupFolders) == 0) {
		return fmt.Errorf("protected ledger and backup folder lists must both be populated or both be empty")
	}
	if len(record.Ledgers) == 0 && len(record.LinkedLocations) != 0 {
		return fmt.Errorf("linked locations require a protected ledger")
	}
	for _, path := range append(slices.Clone(record.Ledgers), record.LinkedLocations...) {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("invalid protected ledger path %q", path)
		}
	}
	for _, folder := range record.BackupFolders {
		if !validBackupProjectID(folder) {
			return fmt.Errorf("invalid protected backup folder %q", folder)
		}
	}
	return nil
}

// The ledger itself may be absent (for example before a restore). Resolve its
// existing parent, and resolve a ledger symlink too if one is present, so
// different spellings of a shared ledger cannot bypass the list.
func canonicalLedgerPath(path string) (string, error) {
	return resolvePathAllowMissing(path, 0)
}

// EvalSymlinks requires every component to exist. A missing member can still
// be the target of a symlink (for example the next dated journal file).
// Resolve the existing prefix and any dangling links before comparing paths.
func resolvePathAllowMissing(path string, depth int) (string, error) {
	path, err := absoluteRawPath(path)
	if err != nil {
		return "", err
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err == nil {
		return canonical, nil
	}
	if !errors.Is(err, os.ErrNotExist) || depth >= 255 {
		return "", fmt.Errorf("resolve ledger %q: %w", path, err)
	}
	parent, name := splitRawPath(path)
	parent, err = resolvePathAllowMissing(parent, depth+1)
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(parent, name)
	info, err := os.Lstat(candidate)
	if errors.Is(err, os.ErrNotExist) {
		return candidate, nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect path %q: %w", candidate, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return candidate, nil
	}
	target, err := os.Readlink(candidate)
	if err != nil {
		return "", fmt.Errorf("read symlink %q: %w", candidate, err)
	}
	if !filepath.IsAbs(target) {
		target = parent + string(filepath.Separator) + target
	}
	return resolvePathAllowMissing(target, depth+1)
}

// Like filepath.Abs, but preserve parent traversal until symlinks have
// been resolved. The current directory's spelling may itself be a link.
func absoluteRawPath(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	directory, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve current directory: %w", err)
	}
	return directory + string(filepath.Separator) + path, nil
}

// Resolve the parent first so a recorded path remains protected even if the
// ledger directory itself is absent or has been replaced with a symlink.
func ledgerPathWithResolvedParent(path string) (string, error) {
	parent, name := splitRawPath(path)
	parent, err := resolvePathAllowMissing(parent, 0)
	if err != nil {
		return "", fmt.Errorf("resolve ledger parent %q: %w", path, err)
	}
	return filepath.Join(parent, name), nil
}

// Split without cleaning: symlink/.. refers to the parent of the symlink
// target, which can differ from the lexical parent.
func splitRawPath(path string) (parent, name string) {
	trimmed := strings.TrimRight(path, string(filepath.Separator))
	if trimmed == "" && filepath.IsAbs(path) {
		return string(filepath.Separator), ""
	}
	parent, name = filepath.Split(trimmed)
	if parent == "" {
		parent = "."
	}
	return parent, name
}

// ResolveFileParent resolves a file's existing parent in filesystem order.
// Keep the last component so a writer that replaces a symlink still replaces
// the directory entry itself. Archive callers can use this path for both
// temporary files and the final operation.
func ResolveFileParent(path string) (string, error) {
	parent, name := filepath.Split(path)
	if name == "" {
		return "", fmt.Errorf("file name is required")
	}
	if parent == "" {
		parent = "."
	}
	parent, err := absoluteRawPath(parent)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", fmt.Errorf("resolve file parent %q: %w", path, err)
	}
	return filepath.Join(resolved, name), nil
}
