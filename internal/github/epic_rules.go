package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
)

const actionsAppID = 15368

// EpicRequiredChecks is the full PR gate required on both protected branches
// by ADR-0016 and the epic branch protection recipe.
func EpicRequiredChecks() []string {
	return []string{"checks", "quality", "tests (0)", "tests (1)", "tests (2)", "tests (3)"}
}

type branchRule struct {
	Type       string `json:"type"`
	RulesetID  int64  `json:"ruleset_id"`
	Parameters struct {
		Strict bool `json:"strict_required_status_checks_policy"`
		Checks []struct {
			Context       string `json:"context"`
			IntegrationID int64  `json:"integration_id"`
		} `json:"required_status_checks"`
	} `json:"parameters"`
}

// RequireEpicRules uses GitHub's effective rules for the exact branch, then
// verifies that their originating rulesets are active and have no bypasses.
// The namespace audit is useful for installation; a sample branch or a local
// ruleset definition cannot establish present protection of this branch.
func (client *Client) RequireEpicRules(ctx context.Context) error {
	pages, err := client.epicPages(ctx, "rules/branches/"+url.PathEscape(client.branch)+"?per_page=100")
	if err != nil {
		return err
	}
	noBypass := map[int64]bool{}
	types := map[string]bool{}
	checks := map[string]bool{}
	strict := false
	for _, page := range pages {
		var rules []branchRule
		if err := json.Unmarshal(page, &rules); err != nil || rules == nil {
			return unavailable(MalformedResponse, "invalid effective branch rules", err)
		}
		for _, rule := range rules {
			if rule.RulesetID <= 0 || rule.Type == "" {
				return unavailable(MalformedResponse, "missing effective rule identity", nil)
			}
			allowed, seen := noBypass[rule.RulesetID]
			if !seen {
				allowed, err = client.enforcedRuleset(ctx, rule.RulesetID)
				if err != nil {
					return err
				}
				noBypass[rule.RulesetID] = allowed
			}
			if !allowed {
				continue
			}
			types[rule.Type] = true
			if rule.Type == "required_status_checks" {
				strict = strict || rule.Parameters.Strict && len(rule.Parameters.Checks) != 0
				for _, check := range rule.Parameters.Checks {
					if check.IntegrationID == actionsAppID {
						checks[check.Context] = true
					}
				}
			}
		}
	}
	if !types["pull_request"] || !types["non_fast_forward"] || !types["deletion"] || !strict || slices.ContainsFunc(EpicRequiredChecks(), func(name string) bool { return !checks[name] }) {
		return fmt.Errorf("branch %s lacks active no-bypass pull request, up-to-date CI, deletion or force-push protection", client.branch)
	}
	return nil
}

func (client *Client) enforcedRuleset(ctx context.Context, id int64) (bool, error) {
	data, err := client.api(ctx, "rulesets/"+strconv.FormatInt(id, 10)+"?includes_parents=true", "{id, target, enforcement, bypass_actors}")
	if err != nil {
		return false, err
	}
	var rule struct {
		ID          int64             `json:"id"`
		Target      string            `json:"target"`
		Enforcement string            `json:"enforcement"`
		Bypasses    []json.RawMessage `json:"bypass_actors"`
	}
	if err := requiredObject(data, &rule, "id", "target", "enforcement"); err != nil {
		return false, err
	}
	if rule.ID != id {
		return false, unavailable(MalformedResponse, "ruleset identity differs", nil)
	}
	return rule.Target == "branch" && rule.Enforcement == "active" && rule.Bypasses != nil && len(rule.Bypasses) == 0, nil
}
