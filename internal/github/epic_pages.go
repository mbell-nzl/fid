package github

import (
	"context"
	"encoding/json"
	"fmt"
)

// epicPages reads REST collections with gh's page traversal. Validate the
// complete slurped response before any observation can grant permission.
func (client *Client) epicPages(ctx context.Context, path string) ([]json.RawMessage, error) {
	response, err := client.request(ctx, []string{"api", "--hostname", "github.com", "--method", "GET", "repos/" + client.repo.String() + "/" + path, "--paginate", "--slurp"}, false)
	if err != nil {
		return nil, err
	}
	var pages []json.RawMessage
	if err := validateJSON(response); err != nil {
		return nil, unavailable(MalformedResponse, "invalid paginated response", err)
	}
	if err := json.Unmarshal(response, &pages); err != nil || len(pages) == 0 || len(pages) > maxCIPages {
		return nil, unavailable(MalformedResponse, "missing or invalid pages", err)
	}
	return pages, nil
}

// epicCollection checks pagination totals as well as page lengths. A partial
// collection cannot establish that all required checks passed.
func epicCollection[T any](pages []json.RawMessage, field string) ([]T, error) {
	var all []T
	total := -1
	for _, page := range pages {
		var envelope struct {
			Total int `json:"total_count"`
		}
		if err := requiredObject(page, &envelope, "total_count", field); err != nil {
			return nil, err
		}
		if total < 0 {
			total = envelope.Total
		}
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(page, &fields)
		var items []T
		if err := json.Unmarshal(fields[field], &items); err != nil || items == nil || total < 0 || envelope.Total != total || len(items) != min(pageSize, total-len(all)) {
			return nil, unavailable(MalformedResponse, "incomplete or changing "+field+" pagination", err)
		}
		all = append(all, items...)
	}
	if len(all) != total || len(pages) != max(1, (total+pageSize-1)/pageSize) {
		return nil, fmt.Errorf("incomplete %s: received %d of %d", field, len(all), total)
	}
	return all, nil
}
