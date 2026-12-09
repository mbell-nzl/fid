package main

import (
	"fmt"
	"runtime/debug"
)

func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "VCS information unavailable"
	}
	return formatBuildVersion(info.Settings)
}

func formatBuildVersion(settings []debug.BuildSetting) string {
	var revision, commitTime, modified string
	for _, setting := range settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.time":
			commitTime = setting.Value
		case "vcs.modified":
			modified = setting.Value
		}
	}
	if len(revision) < 12 || commitTime == "" || modified == "" {
		return "VCS information unavailable"
	}
	return fmt.Sprintf("revision %s, commit %s, modified=%s", revision[:12], commitTime, modified)
}
