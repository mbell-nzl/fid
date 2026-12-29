package epicwork

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
)

// In the re-approval preview, show the actual changed values, down to an
// individual criterion. The complete proposed binding is still signed.
func reapprovalDelta(root string, prior epicrun.Permission, p PreApprovalPreview) ([]string, error) {
	before, after := prior.Plan.Snapshot, p.Plan.Binding.Snapshot
	var delta []string
	delta = appendFieldChange(delta, "Epic scheduling", before.Scheduling, after.Scheduling)
	delta = appendFieldChange(delta, "Epic blockers", before.BlockedBy, after.BlockedBy)
	delta = appendFieldChange(delta, "Protected paths", prior.ProtectedPaths, p.ProtectedPaths)
	if slices.Equal(before.Validations, after.Validations) {
		delta = appendFieldChange(delta, "Validation list revision", prior.Plan.Generation, p.Plan.Binding.Generation)
	}
	for _, task := range after.Tasks {
		old := before.Task(task.ID)
		if old == nil {
			index := slices.IndexFunc(p.Plan.Tasks, func(t epicplan.Task) bool { return t.ID == task.ID })
			if index == -1 {
				return nil, fmt.Errorf("preview has no task %s", task.ID)
			}
			delta = append(delta, "Added "+task.Kind+" "+task.ID+" · "+p.Plan.Tasks[index].Title)
			empty := epicplan.TaskBinding{ID: task.ID, Kind: task.Kind, BlockedBy: []string{}, Blocks: []string{}}
			delta = append(delta, taskDelta(empty, task)...)
			continue
		}
		delta = append(delta, taskDelta(*old, task)...)
	}
	delta = append(delta, validationDelta(before.Validations, after.Validations)...)
	docs, err := documentDelta(root, before.Documents, after.Documents, p.Documents)
	return append(delta, docs...), err
}

func appendFieldChange(delta []string, label string, before, after any) []string {
	old, now := encode(before), encode(after)
	if old != now {
		delta = append(delta, label+": "+old+" → "+now)
	}
	return delta
}

func taskDelta(before, after epicplan.TaskBinding) []string {
	var delta []string
	for _, c := range after.Criteria {
		index := slices.IndexFunc(before.Criteria, func(old epicplan.Criterion) bool { return old.ID == c.ID })
		if index == -1 {
			delta = append(delta, after.ID+" added criterion "+c.ID+" · "+c.Text)
		} else {
			delta = append(delta, changedFields(after.ID+" criterion "+c.ID, before.Criteria[index], c)...)
		}
	}
	for _, c := range before.Criteria {
		if !slices.ContainsFunc(after.Criteria, func(now epicplan.Criterion) bool { return now.ID == c.ID }) {
			delta = append(delta, after.ID+" removed criterion "+c.ID+" · "+c.Text)
		}
	}
	before.Criteria, after.Criteria = nil, nil
	return append(delta, changedFields(after.ID, before, after)...)
}

func validationDelta(before, after []epicplan.Validation) []string {
	var delta []string
	for _, v := range after {
		index := slices.IndexFunc(before, func(old epicplan.Validation) bool { return old.ID == v.ID })
		if index == -1 {
			delta = append(delta, "Added validation "+v.ID+" · "+v.Claim+" · "+v.Verifier+" · "+v.Timing())
			if v.Recipe != "" {
				delta = append(delta, v.ID+" recipe "+v.Recipe)
			}
		} else {
			delta = append(delta, changedFields(v.ID+" validation", before[index], v)...)
		}
	}
	for _, v := range before {
		if !slices.ContainsFunc(after, func(now epicplan.Validation) bool { return now.ID == v.ID }) {
			delta = append(delta, "Removed validation "+v.ID+" · "+v.Claim+" · "+v.Verifier+" · "+v.Timing())
		}
	}
	return delta
}

// Both values are typed plan fields that can always be encoded as JSON.
func changedFields(label string, before, after any) []string {
	var old, now map[string]json.RawMessage
	_ = json.Unmarshal([]byte(encode(before)), &old)
	_ = json.Unmarshal([]byte(encode(after)), &now)
	keys := maps.Clone(old)
	maps.Copy(keys, now)
	var delta []string
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if string(old[key]) == string(now[key]) {
			continue
		}
		render := func(value json.RawMessage) string {
			if len(value) == 0 {
				return "(absent)"
			}
			var text string
			if value[0] == '"' && json.Unmarshal(value, &text) == nil {
				return text
			}
			return string(value)
		}
		delta = append(delta, label+" "+strings.ReplaceAll(key, "_", " ")+": "+render(old[key])+" → "+render(now[key]))
	}
	return delta
}

func documentDelta(root string, before, after *epicplan.Documents, contents map[string]string) ([]string, error) {
	var delta []string
	seen := map[string]bool{}
	for _, doc := range after.Files {
		if slices.Contains(before.Files, doc) {
			continue
		}
		delta = append(delta, doc.Subject+" "+doc.Path+" · "+doc.Digest)
		if seen[doc.Path] {
			continue
		}
		seen[doc.Path] = true
		index := slices.IndexFunc(before.Files, func(old epicplan.Document) bool { return old.Path == doc.Path })
		if index == -1 {
			for _, line := range strings.Split(strings.TrimSuffix(contents[doc.Path], "\n"), "\n") {
				delta = append(delta, "+"+line)
			}
			continue
		}
		old := before.Files[index]
		if old.Digest == doc.Digest {
			continue
		}
		delta = append(delta, "Previous "+old.Path+" · "+old.Digest)
		if _, err := readablePlanDocument(root, before.Commit, old.Path, old.Digest); err != nil {
			return nil, err
		}
		diff, err := planDocumentDiff(root, before.Commit, after.Commit, doc.Path)
		if err != nil {
			return nil, err
		}
		delta = append(delta, strings.Split(diff, "\n")...)
	}
	for _, old := range before.Files {
		if !slices.ContainsFunc(after.Files, func(doc epicplan.Document) bool { return doc.Subject == old.Subject && doc.Path == old.Path }) {
			delta = append(delta, "Removed document link "+old.Subject+" "+old.Path+" · "+old.Digest)
		}
	}
	return delta, nil
}

func planDocumentDiff(root, before, after, name string) (string, error) {
	cmd := exec.Command("git", "-C", root, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--text", "--unified=0", "--output-indicator-new=+", "--output-indicator-old=-", "--output-indicator-context= ", before, after, "--", path.Clean(name))
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1",
		"GIT_DIFF_OPTS=--unified=0", "GIT_LITERAL_PATHSPECS=1", "GIT_GLOB_PATHSPECS=0", "GIT_NOGLOB_PATHSPECS=0", "GIT_ICASE_PATHSPECS=0")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("diff approved document %s: %w", name, err)
	}
	_, diff, found := strings.Cut(string(out), "\n@@ ")
	if !found {
		return "", fmt.Errorf("changed document %s has no readable diff", name)
	}
	var lines []string
	for _, line := range strings.Split("@@ "+diff, "\n") {
		switch {
		case strings.HasPrefix(line, "@@ "):
			header, _, _ := strings.Cut(line[3:], " @@")
			lines = append(lines, "@@ "+header+" @@")
		case strings.HasPrefix(line, "+"), strings.HasPrefix(line, "-"), strings.HasPrefix(line, "\\ "):
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n"), nil
}
