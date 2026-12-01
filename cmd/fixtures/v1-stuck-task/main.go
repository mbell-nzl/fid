// Command v1-stuck-task stages RESET V1 in an isolated, disposable repository.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "fid-v1-")
	if err != nil {
		return fmt.Errorf("create fixture: %w", err)
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolve fixture directory: %w", err)
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("resolve fixture directory: %w", err)
	}
	if err := isolate(dir); err != nil {
		return fmt.Errorf("isolate fixture (delete %s): %w", dir, err)
	}
	f, err := stage(dir, time.Now())
	if err != nil {
		return fmt.Errorf("stage fixture (delete %s): %w", dir, err)
	}
	fmt.Printf("Fixture directory: %s\nStart directory: %s\nUser config directory: %s\nStuck task: %s\nEpic: %s\n", dir, f.builder, filepath.Join(dir, "config"), f.task, f.epic)
	fmt.Printf("\nIn a fresh terminal, paste this setup line before starting the timer:\nexport XDG_CONFIG_HOME=%s; cd -- %s\n", shellQuote(filepath.Join(dir, "config")), shellQuote(f.builder))
	fmt.Printf("\nWhen finished, leave the fixture directory, close that terminal, then delete the fixture:\nrm -rf -- %s\n", shellQuote(dir))
	return nil
}

func shellQuote(text string) string { return "'" + strings.ReplaceAll(text, "'", "'\"'\"'") + "'" }

// Only this disposable process changes environment. All package calls and git
// children therefore use the fixture's config, cache and identity, even when
// launched from a checkout, a git hook, or a configured developer's shell.
func isolate(dir string) error {
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "GIT_") {
			if err := os.Unsetenv(name); err != nil {
				return err
			}
		}
	}
	for name, value := range map[string]string{
		"HOME": filepath.Join(dir, "home"), "XDG_CONFIG_HOME": filepath.Join(dir, "config"),
		"XDG_CACHE_HOME": filepath.Join(dir, "cache"), "TMPDIR": dir,
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_TERMINAL_PROMPT": "0",
		"GIT_CEILING_DIRECTORIES": dir,
	} {
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	return nil
}
