package config

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// readUserSettings keeps the strict user-config subset: two named tables,
// quoted backup strings and a positive TOML integer for check concurrency.
func readUserSettings(path string) (UserConfig, error) {
	result := UserConfig{MaxParallelChecks: 1}
	info, err := os.Lstat(path)
	if err != nil {
		return result, err
	}
	if !info.Mode().IsRegular() {
		return result, fmt.Errorf("read config %q: expected a regular file", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer closeConfigFile(file)
	scanner := bufio.NewScanner(file)
	section := ""
	tables, keys := map[string]bool{}, map[string]bool{}
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			header, _, _ := strings.Cut(line, "#")
			header = strings.TrimSpace(header)
			if (header != "[backup]" && header != "[checks]") || tables[header] {
				return result, fmt.Errorf("unsupported or duplicate section %q", header)
			}
			tables[header] = true
			section = strings.Trim(header, "[]")
			continue
		}
		name, raw, ok := splitAssignment(line)
		key := section + "." + name
		if !ok || keys[key] || (key != "backup.target" && key != "checks.max_parallel") {
			return result, fmt.Errorf("unsupported, duplicate or invalid key %q", key)
		}
		keys[key] = true
		if key == "backup.target" {
			result.BackupTarget, err = parseTOMLString(raw)
		} else {
			var value struct{ Value int64 }
			_, err = toml.Decode("Value = "+raw, &value)
			if err == nil && value.Value < 1 {
				err = fmt.Errorf("expected a positive integer (1..9223372036854775807)")
			}
			result.MaxParallelChecks = value.Value
		}
		if err != nil {
			return result, fmt.Errorf("%s: %w", key, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return result, err
	}
	return result, nil
}
