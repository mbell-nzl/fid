package main

import (
	"fmt"
	"sort"
	"strings"
)

func formatJournalMap(values map[string]any) string {
	if len(values) == 0 {
		return "{}"
	}

	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s:%v", key, values[key]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}
