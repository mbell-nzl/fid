package epicplan

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/policy"
)

// Documents attests the locally known default-branch versions of all linked
// plan documents. Subject identifies the issue or validation owning each link.
type Documents struct {
	Commit string     `json:"commit,omitempty"`
	Files  []Document `json:"files"`
}

type Document struct {
	Subject string `json:"subject"`
	Path    string `json:"path"`
	Digest  string `json:"digest,omitempty"`
	Missing bool   `json:"missing,omitempty"`
}

func documentLinks(q db.Queryer, epic string, snapshot *Snapshot, allRecipes bool) ([]Document, error) {
	rows, err := q.Query(`SELECT i.id,i.spec_md_path FROM issues i LEFT JOIN issues p ON p.id=i.parent_id
 WHERE i.spec_md_path IS NOT NULL AND (i.id=? OR (i.kind='task' AND i.parent_id=?) OR (i.kind='subtask' AND p.parent_id=?))
 ORDER BY i.id`, epic, epic, epic)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	files := []Document{}
	for rows.Next() {
		var d Document
		if err := rows.Scan(&d.Subject, &d.Path); err != nil {
			return nil, err
		}
		files = append(files, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, v := range snapshot.Validations {
		if v.Verifier == "human" || allRecipes && v.Recipe != "" {
			files = append(files, Document{Subject: v.ID, Path: v.Recipe})
		}
	}
	return files, nil
}

// ReadDocument hashes the exact bytes of a regular committed file. Absence is
// evidence too; an unreadable object or non-regular entry is an error.
func ReadDocument(root, commit, name string) (Document, error) {
	d, _, err := ReadDocumentContent(root, commit, name)
	return d, err
}

// ReadDocumentContent also returns the attested bytes for recipe display.
func ReadDocumentContent(root, commit, name string) (Document, []byte, error) {
	d := Document{Path: name}
	if !validDocumentPath(name) {
		return d, nil, fmt.Errorf("invalid plan document path %q", name)
	}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		// Use exact, case-sensitive paths regardless of the caller's Git environment.
		cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1",
			"GIT_LITERAL_PATHSPECS=1", "GIT_GLOB_PATHSPECS=0", "GIT_NOGLOB_PATHSPECS=0", "GIT_ICASE_PATHSPECS=0")
		return cmd.Output()
	}
	clean := path.Clean(name)
	entry, err := git("ls-tree", "-z", commit, "--", clean)
	if err != nil {
		return d, nil, fmt.Errorf("read plan document %s at %s: %w", name, commit, err)
	}
	if len(entry) == 0 {
		d.Missing = true
		return d, nil, nil
	}
	header, filename, ok := strings.Cut(strings.TrimSuffix(string(entry), "\x00"), "\t")
	fields := strings.Fields(header)
	if !ok || filename != clean || len(fields) != 3 || fields[1] != "blob" || fields[0] != "100644" && fields[0] != "100755" {
		return d, nil, fmt.Errorf("plan document %s is not a regular file at %s", name, commit)
	}
	data, err := git("cat-file", "blob", fields[2])
	if err != nil {
		return d, nil, fmt.Errorf("read plan document %s at %s: %w", name, commit, err)
	}
	d.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(data))
	return d, data, nil
}

func validDocumentPath(name string) bool {
	clean := path.Clean(name)
	return clean != "." && clean != ".." && !strings.HasPrefix(clean, "/") &&
		!strings.HasPrefix(clean, "../") && !strings.ContainsRune(name, 0)
}

func validHex(value string, length int) bool {
	return len(value) == length && strings.Trim(value, "0123456789abcdef") == ""
}

func ValidDocumentDigest(digest string) bool {
	return strings.HasPrefix(digest, "sha256:") && validHex(strings.TrimPrefix(digest, "sha256:"), 64)
}

func (d Document) valid() bool {
	return validDocumentPath(d.Path) && (d.Missing && d.Digest == "" ||
		!d.Missing && ValidDocumentDigest(d.Digest))
}

// documentUnavailable distinguishes missing Git evidence from a projection error.
type documentUnavailable struct{ error }

func (e documentUnavailable) Unwrap() error { return e.error }

func readDocuments(q db.Queryer, epic, root string, snapshot *Snapshot) (*Documents, error) {
	files, err := documentLinks(q, epic, snapshot, false)
	if err != nil {
		return nil, err
	}
	docs := &Documents{Files: files}
	if len(files) == 0 {
		return docs, nil
	}
	source, err := policy.DefaultSource(root)
	if err != nil {
		return nil, documentUnavailable{err}
	}
	return readDocumentsAt(root, source.Commit, files)
}

func readDocumentsAt(root, commit string, files []Document) (*Documents, error) {
	docs := &Documents{Files: files}
	if len(files) == 0 {
		return docs, nil
	}
	docs.Commit = commit
	var err error
	byPath := map[string]Document{}
	for i, link := range files {
		d, found := byPath[link.Path]
		if !found {
			d, err = ReadDocument(root, commit, link.Path)
			if err != nil {
				return nil, documentUnavailable{err}
			}
			byPath[link.Path] = d
		}
		d.Subject = link.Subject
		files[i] = d
	}
	return docs, nil
}

// LiveBinding adds the external Git attestation to the ledger-only plan.
func LiveBinding(q db.Queryer, epic, root string) (Binding, error) {
	b, err := FullBinding(q, epic)
	if err != nil {
		return b, err
	}
	b.Snapshot.Documents, err = readDocuments(q, epic, root, b.Snapshot)
	if err != nil {
		return b, err
	}
	return snapshotBinding(*b.Snapshot, b.Generation)
}

// BoundDocuments validates an approval's attested links and digest grammar
// against the ledger. Git is deliberately absent from journal admission.
func BoundDocuments(q db.Queryer, epic string, b Binding, docs *Documents) (Binding, error) {
	return boundDocuments(q, epic, b, docs, false)
}

func boundDocuments(q db.Queryer, epic string, b Binding, docs *Documents, allRecipes bool) (Binding, error) {
	links, err := documentLinks(q, epic, b.Snapshot, allRecipes)
	if err != nil {
		return b, err
	}
	if docs.Files == nil || len(links) != len(docs.Files) ||
		(len(links) != 0 && !validHex(docs.Commit, 40) && !validHex(docs.Commit, 64)) ||
		(len(links) == 0 && docs.Commit != "") {
		return b, fmt.Errorf("invalid plan document attestation")
	}
	byPath := map[string]Document{}
	for i, link := range links {
		d := docs.Files[i]
		if d.Subject != link.Subject || d.Path != link.Path || !d.valid() {
			return b, fmt.Errorf("plan document attestation differs from link %s %s", link.Subject, link.Path)
		}
		if prior, ok := byPath[d.Path]; ok && (prior.Digest != d.Digest || prior.Missing != d.Missing) {
			return b, fmt.Errorf("inconsistent plan document attestation for %s", d.Path)
		}
		byPath[d.Path] = d
	}
	b.Snapshot.Documents = docs
	return snapshotBinding(*b.Snapshot, b.Generation)
}

// For replay, today's links are observable but file versions are not. Reuse
// the attested bytes for matching paths, checking link changes independently.
func replayDocuments(q db.Queryer, epic string, snapshot *Snapshot, prior *Documents) (*Documents, error) {
	links, err := documentLinks(q, epic, snapshot, false)
	if err != nil {
		return nil, err
	}
	for i, link := range links {
		for _, old := range prior.Files {
			if old.Path == link.Path {
				links[i].Digest, links[i].Missing = old.Digest, old.Missing
				break
			}
		}
	}
	return &Documents{Commit: prior.Commit, Files: links}, nil
}

func documentChanges(before, after *Documents, exceptions []blockerException) []string {
	if after == nil {
		return nil
	}
	var old []Document
	if before != nil {
		old = before.Files
	}
	var result []string
	for _, d := range after.Files {
		if slices.Contains(old, d) {
			continue
		}
		// A newly discovered blocker can refer to text already approved.
		if slices.ContainsFunc(exceptions, func(e blockerException) bool {
			return e.Task.ID == d.Subject && e.Task.BriefPath != nil && *e.Task.BriefPath == d.Path
		}) &&
			slices.ContainsFunc(old, func(p Document) bool { return p.Path == d.Path && p.Digest == d.Digest && p.Missing == d.Missing }) {
			continue
		}
		result = append(result, fmt.Sprintf("%s %s document changed", d.Subject, d.Path))
	}
	for _, d := range old {
		if !slices.ContainsFunc(after.Files, func(p Document) bool { return p.Subject == d.Subject && p.Path == d.Path }) {
			result = append(result, fmt.Sprintf("%s %s document link removed", d.Subject, d.Path))
		}
	}
	for _, e := range exceptions {
		if e.Task.BriefPath != nil && *e.Task.BriefPath != "" &&
			!slices.ContainsFunc(after.Files, func(d Document) bool { return d.Subject == e.Task.ID }) {
			result = append(result, fmt.Sprintf("%s %s document link removed", e.Task.ID, *e.Task.BriefPath))
		}
	}
	return result
}

// recipeCurrent compares the pass's recipe with the current locally known
// default. Older passes have a commit but no digest, so read their recorded
// commit when available. Replaying Events never invokes this check.
func recipeCurrent(v Validation, p Pass, closed CloseBinding, roots []string) bool {
	if v.Verifier != "human" || slices.Contains(closed.Results, p.ID) || len(roots) == 0 || roots[0] == "" {
		return true
	}
	root := roots[0]
	digest := p.RecipeDigest
	if digest == "" {
		original, err := ReadDocument(root, p.Commit, v.Recipe)
		if err != nil || original.Missing {
			return false
		}
		digest = original.Digest
	}
	source, err := policy.DefaultSource(root)
	if err != nil {
		return false
	}
	current, err := ReadDocument(root, source.Commit, v.Recipe)
	return err == nil && !current.Missing && current.Digest == digest
}

// RunBindingAt binds the full plan, including every linked recipe, at the
// exact starting commit. Ordinary approvals retain their historical grammar.
func RunBindingAt(q db.Queryer, epic, root, commit string) (Binding, error) {
	b, err := FullBinding(q, epic)
	if err != nil {
		return b, err
	}
	files, err := documentLinks(q, epic, b.Snapshot, true)
	if err != nil {
		return b, err
	}
	b.Snapshot.Documents, err = readDocumentsAt(root, commit, files)
	if err != nil {
		return b, err
	}
	return snapshotBinding(*b.Snapshot, b.Generation)
}

// BoundRunDocuments checks the recorded links without reading Git during replay.
func BoundRunDocuments(q db.Queryer, epic string, b Binding, docs *Documents) (Binding, error) {
	return boundDocuments(q, epic, b, docs, true)
}
