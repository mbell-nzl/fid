package epicwork

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

type reportModels struct {
	models  []string
	unknown bool
}

func (r *reportReader) readModels(task string) (reportModels, error) {
	var models reportModels
	rows, err := r.conn.Query(`SELECT DISTINCT actor,model FROM holds WHERE task_id=? ORDER BY actor,model`, task)
	if err != nil {
		return models, err
	}
	defer func() { _ = rows.Close() }()
	found := false
	for rows.Next() {
		found = true
		var actor, model string
		if err := rows.Scan(&actor, &model); err != nil {
			return models, err
		}
		if model != "" {
			models.models = append(models.models, model)
			r.add(reportReviews, task, "builder %s · %s", actor, model)
		} else if strings.HasPrefix(actor, "human:") {
			r.add(reportReviews, task, "builder %s · manual", actor)
		} else {
			models.unknown = true
			r.add(reportReviews, task, "builder %s · builder model not known", actor)
		}
	}
	if !found {
		models.unknown = true
		r.add(reportReviews, task, "builder model not known (no holds recorded)")
	}
	return models, rows.Err()
}

func (m reportModels) relationship(reviewer string) string {
	if reviewer == "" {
		return "reviewer model not known"
	}
	family, _, _ := strings.Cut(reviewer, "/")
	for _, built := range m.models {
		builtFamily, _, _ := strings.Cut(built, "/")
		if family == builtFamily {
			return "same model family as builder (" + built + ")"
		}
	}
	if m.unknown {
		return "other-model attribution not known"
	}
	if len(m.models) == 0 {
		return "manual builder recorded"
	}
	return "different from recorded builder model families"
}

func (r *reportReader) readReviews(t taskReport) error {
	models, err := r.readModels(t.ID)
	if err != nil {
		return err
	}
	rounds := t.rounds
	open, ordinary, judge := 0, 0, false
	ids := map[string]bool{}
	for _, round := range rounds {
		ids[round.ID] = true
		if round.Stream == "judge" {
			current, err := r.readJudge(t, round, models)
			if err != nil {
				return err
			}
			judge = judge || current
			continue
		}
		ordinary++
		r.add(reportReviews, t.ID, "%s · %s · %s · %s · %s · %s · %s · %s · %s",
			round.ID, round.Stream, round.Verdict, strings.Join(round.Profiles, ", "), round.Reviewer.Actor, unknown(round.Reviewer.Model),
			models.relationship(round.Reviewer.Model), round.Binding.Head, t.reviewBindingState(round.Binding.Algorithm, round.Binding.Fingerprint))
		n, err := r.openFindings(round)
		if err != nil {
			return err
		}
		open += n
	}
	if ordinary == 0 {
		r.add(reportFindings, t.ID, "findings not known (no reviews recorded)")
	} else if open == 0 {
		r.add(reportFindings, t.ID, "No open findings recorded")
	}
	if c := t.completion; c != nil {
		for _, id := range c.RoundIDs {
			if !ids[id] {
				r.add(reportReviews, t.ID, "completion review receipt %s missing", id)
			}
		}
	}
	if !judge {
		r.add(reportReviews, t.ID, "judge evidence missing (%s)", t.handoffDescription())
	}
	return r.missingReviews(t, rounds)
}

func (r *reportReader) readJudge(t taskReport, round reviewrecord.Round, models reportModels) (bool, error) {
	current := false
	state := "currency not known"
	if t.handoff != nil && (round.HandoffID == t.handoff.ID || t.binding.Fingerprint != "") {
		var err error
		current, err = reviewrecord.JudgeCurrent(r.conn, round, *t.handoff, reviewrecord.Bind(t.binding))
		if err != nil {
			return false, err
		}
		state = "stale"
		if current {
			state = "current for recorded hand-off"
		}
	}
	view, err := reviewrecord.VisibleRound(r.conn, round)
	if err != nil {
		return false, err
	}
	if view.Sealed {
		r.add(reportReviews, t.ID, "%s · judge · sealed · %s", round.ID, state)
	} else {
		r.add(reportReviews, t.ID, "%s · judge · %s · %s · %s · %s · %s · %s", round.ID, round.Verdict, round.Reviewer.Actor, unknown(round.Reviewer.Model), models.relationship(round.Reviewer.Model), round.Binding.Head, state)
	}
	return current, nil
}

func (r *reportReader) openFindings(round reviewrecord.Round) (int, error) {
	open := 0
	for _, f := range round.Findings {
		closure, err := reviewrecord.ReadClosure(r.conn, f.ID)
		if err != nil {
			return 0, err
		}
		if closure != nil {
			continue
		}
		open++
		location := ""
		var literals []string
		if f.Location != nil {
			path := fmt.Sprintf("%s:%d", f.Location.File, f.Location.Line)
			location = " · " + path
			literals = []string{path}
		}
		r.add(reportFindings, round.TaskID, "%s · %s · %s · %s%s · %s", f.ID, f.Severity, f.Profile, round.ID, location, f.Summary).Literals = literals
	}
	return open, nil
}

func (r *reportReader) missingReviews(t taskReport, rounds []reviewrecord.Round) error {
	if t.handoff == nil {
		r.add(reportReviews, t.ID, "review evidence missing (no hand-off recorded)")
		return nil
	}
	if t.frozen == nil {
		r.add(reportReviews, t.ID, "review requirements missing (hand-off policy missing)")
		return nil
	}
	h := *t.handoff
	if h.Target == nil {
		h.Lane = t.effectiveLane
	}
	profiles, err := reviewrecord.RequiredProfiles(h, *t.frozen)
	if err != nil {
		r.add(reportReviews, t.ID, "review requirements missing: %s", err)
		return nil
	}
	streams := []string{}
	if len(profiles) > 0 {
		streams = append(streams, "primary")
	}
	if h.Lane == "assured" && (h.Target != nil || t.frozen.Lanes["assured"].SeparateReviewRequired()) {
		streams = append(streams, "separate")
	}
	for _, stream := range streams {
		var latest *reviewrecord.Round
		for i := range rounds {
			round := &rounds[i]
			if round.Stream == stream && t.binding.Fingerprint != "" && round.Binding.Algorithm == t.binding.Algorithm && round.Binding.Fingerprint == t.binding.Fingerprint {
				latest = round
			}
		}
		if latest == nil {
			r.add(reportReviews, t.ID, "%s review evidence missing for %s", stream, h.Head)
			continue
		}
		for _, profile := range profiles {
			if !slices.Contains(latest.Profiles, profile) {
				r.add(reportReviews, t.ID, "%s review profile %s missing for %s", stream, profile, h.Head)
			}
		}
	}
	return nil
}

func unknown(value string) string {
	if value == "" {
		return "not known"
	}
	return value
}
