package checkrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Zombies can remain until an unrelated reaper waits for them. They cannot
// execute and must not prevent recovery of a killed check's slot.
func groupExecuting(group int) (bool, error) {
	want := strconv.Itoa(group)
	if runtime.GOOS != "linux" {
		data, err := exec.Command("ps", "-axo", "pgid=,stat=").Output()
		if err != nil {
			return false, err
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && fields[0] == want && !strings.HasPrefix(fields[1], "Z") {
				return true, nil
			}
		}
		return false, nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		text := string(data)
		if index := strings.LastIndex(text, ") "); index >= 0 {
			fields := strings.Fields(text[index+2:])
			if len(fields) >= 3 && fields[2] == want && fields[0] != "Z" && fields[0] != "X" {
				return true, nil
			}
		}
	}
	return false, nil
}
