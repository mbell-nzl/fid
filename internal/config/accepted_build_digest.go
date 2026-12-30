package config

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

// The kernel's executable handle identifies the running program even if an
// installation has renamed or replaced the path from which it was launched.
var runningBuildDigest = sync.OnceValues(func() (string, error) {
	executable, err := os.Open("/proc/self/exe")
	if err != nil {
		return "", fmt.Errorf("open running fid executable: %w", err)
	}
	defer closeConfigFile(executable)
	hash := sha256.New()
	if _, err := io.Copy(hash, executable); err != nil {
		return "", fmt.Errorf("digest running fid executable: %w", err)
	}
	return fmt.Sprintf("sha256:%x", hash.Sum(nil)), nil
})

// RunningBuildDigest identifies the exact executable executing a validation.
func RunningBuildDigest() (string, error) { return runningBuildDigest() }

func (stamp *buildStamp) identify() error {
	if stamp.digest == "" {
		digest, err := runningBuildDigest()
		if err != nil {
			return unavailableAcceptance(err)
		}
		stamp.digest = digest
	}
	if !validBuildDigest(stamp.digest) {
		return unavailableAcceptance(fmt.Errorf("invalid running executable digest"))
	}
	return nil
}

func validBuildDigest(digest string) bool {
	hex, ok := strings.CutPrefix(digest, "sha256:")
	return ok && len(hex) == sha256.Size*2 && strings.Trim(hex, "0123456789abcdef") == ""
}
