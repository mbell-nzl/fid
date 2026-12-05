package config

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

func parseTOMLString(raw string) (string, error) {
	if len(raw) < 2 || (raw[0] != '"' && raw[0] != '\'') || !utf8.ValidString(raw) {
		return "", fmt.Errorf("expected a single-line quoted string")
	}
	for index := 1; index < len(raw); index++ {
		character := raw[index]
		if character == raw[0] {
			tail := strings.TrimSpace(raw[index+1:])
			if tail != "" && !strings.HasPrefix(tail, "#") {
				break
			}
			if raw[0] == '\'' {
				return raw[1:index], nil
			}
			// Go and TOML share these escapes; a raw tab is legal TOML.
			value, err := strconv.Unquote(strings.ReplaceAll(raw[:index+1], "\t", `\t`))
			if err != nil {
				return "", fmt.Errorf("invalid string: %w", err)
			}
			return value, nil
		}
		if character < 0x20 && character != '\t' || character == 0x7f {
			break
		}
		if raw[0] == '"' && character == '\\' {
			index++
			if index >= len(raw) || !strings.ContainsRune(`btnfr"\uU`, rune(raw[index])) {
				break
			}
		}
	}
	return "", fmt.Errorf("invalid single-line TOML string")
}

func stringConfigContents(section, key, value string) string {
	// JSON's string escapes are valid in TOML basic strings, but JSON can
	// emit DEL raw, which TOML forbids. Escape it as well as the C0 controls.
	quoted, _ := json.Marshal(value)
	return fmt.Sprintf("[%s]\n%s = %s\n", section, key, strings.ReplaceAll(string(quoted), "\x7f", `\u007f`))
}

// writeStringConfig publishes a complete file. A new project identity uses a
// hard link so a concurrent init cannot overwrite an identity already there.
func writeStringConfig(path, contents string, mode fs.FileMode, replace bool) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".fid-config-*")
	if err != nil {
		return fmt.Errorf("stage config %q: %w", path, err)
	}
	defer func() { _ = os.Remove(file.Name()) }()
	defer closeConfigFile(file)
	if err := file.Chmod(mode); err != nil {
		return fmt.Errorf("set config permissions %q: %w", path, err)
	}
	if _, err := file.WriteString(contents); err != nil {
		return fmt.Errorf("write config %q: %w", path, err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync config %q: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close config %q: %w", path, err)
	}
	if replace {
		err = os.Rename(file.Name(), path)
	} else {
		err = os.Link(file.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("publish config %q: %w", path, err)
	}
	return nil
}
