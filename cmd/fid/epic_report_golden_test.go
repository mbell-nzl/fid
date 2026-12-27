package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	reportIdentifiers = regexp.MustCompile(`\b(?:EVT-\d{8}-\d+|[A-Z]{2,4}-[0-9a-f]{6,8}(?:-\d+)?|[0-9a-f]{40})\b`)
	reportTimestamp   = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})\b`)
)

// Name receipts in journal order, independently of the report, so the
// comparison checks which receipt or commit each fact refers to. The locally
// observed default commit may not have a journal record yet. Wall-clock
// times vary between runs, including the relative times of adjacent events.
func reportNormalizer(t *testing.T, f *statusFixture) func(string) string {
	t.Helper()
	names := map[string]string{}
	counts := map[string]int{}
	remember := func(id, prefix string) string {
		if name, ok := names[id]; ok {
			return name
		}
		counts[prefix]++
		name := fmt.Sprintf("%s-%d", prefix, counts[prefix])
		names[id] = name
		return name
	}
	journal := string(mustReadJournal(t, f.workspace))
	for _, id := range reportIdentifiers.FindAllString(journal, -1) {
		prefix, _, found := strings.Cut(id, "-")
		if !found {
			prefix = "commit"
		}
		if prefix == "RND" && strings.Count(id, "-") == 2 {
			last := strings.LastIndex(id, "-")
			names[id] = remember(id[:last], prefix) + id[last:]
			continue
		}
		remember(id, prefix)
	}
	defaultCommit := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk"))
	remember(defaultCommit, "local-commit")
	times := map[string]bool{}
	for _, stamp := range reportTimestamp.FindAllString(journal, -1) {
		times[stamp] = true
	}
	return func(raw string) string {
		raw = reportIdentifiers.ReplaceAllStringFunc(raw, func(id string) string {
			if name, ok := names[id]; ok {
				return name
			}
			return id
		})
		return reportTimestamp.ReplaceAllStringFunc(raw, func(stamp string) string {
			if times[stamp] {
				return "<time>"
			}
			return stamp
		})
	}
}

func assertEpicReportText(t *testing.T, f *statusFixture, output string) {
	t.Helper()
	assertGolden(t, filepath.Join("epic-report", strings.TrimPrefix(t.Name(), "TestEpicReport"), "text.txt"), reportNormalizer(t, f)(output))
}

type normalizedReportFact struct {
	task string
	text string
}

// Compare the complete list, including duplicate and unexpected facts. Keep
// section order and the order of facts within each task's history. Only the
// ordering between tasks (whose IDs are random) is canonicalised.
func assertEpicReportFacts(t *testing.T, f *statusFixture, report map[string]any, stage string) {
	t.Helper()
	normalize := reportNormalizer(t, f)
	var out strings.Builder
	out.WriteString(normalize(report["epic_id"].(string)) + " · " + strconv.Quote(report["title"].(string)) + "\n")
	for _, raw := range report["sections"].([]any) {
		section := raw.(map[string]any)
		heading := section["heading"].(string)
		out.WriteString("\n" + heading + "\n")
		var facts []normalizedReportFact
		for _, raw := range section["facts"].([]any) {
			fact := raw.(map[string]any)
			task, _ := fact["task_id"].(string)
			facts = append(facts, normalizedReportFact{task: normalize(task), text: normalize(fact["text"].(string))})
		}
		orderReportFacts(heading, facts)
		for _, fact := range facts {
			out.WriteString(fact.task + " | " + strconv.Quote(fact.text) + "\n")
		}
	}
	assertGolden(t, filepath.Join("epic-report", strings.TrimPrefix(t.Name(), "TestEpicReport"), stage+".facts"), out.String())
}

func orderReportFacts(heading string, facts []normalizedReportFact) {
	// Plan differences name tasks in their text, within one approval's group.
	// Approvals and validation revisions themselves retain journal order.
	key := func(f normalizedReportFact) string {
		if heading == "PLAN CHANGES" {
			if f.task == "" && strings.HasPrefix(f.text, "FID-") {
				return f.text
			}
			return ""
		}
		return f.task
	}
	for start := 0; start < len(facts); {
		if key(facts[start]) == "" {
			start++
			continue
		}
		end := start + 1
		for end < len(facts) && key(facts[end]) != "" {
			end++
		}
		slices.SortStableFunc(facts[start:end], func(a, b normalizedReportFact) int {
			return strings.Compare(key(a), key(b))
		})
		start = end
	}
}
