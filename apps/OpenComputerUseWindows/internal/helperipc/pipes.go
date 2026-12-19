package helperipc

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
)

// GeneratePipeNames returns fresh control/media named pipe paths for a runtime
// process:
//
//	\\.\pipe\ocu-helper-<runtimePid>-<random>-control
//	\\.\pipe\ocu-helper-<runtimePid>-<random>-media
//
// If runtimePID is <= 0 the current process id is used.
func GeneratePipeNames(runtimePID int) (controlPipe, mediaPipe string, err error) {
	if runtimePID <= 0 {
		runtimePID = os.Getpid()
	}
	var suffix [16]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", "", fmt.Errorf("generate helper pipe suffix: %w", err)
	}
	base := fmt.Sprintf(`\\.\pipe\ocu-helper-%d-%s`, runtimePID, hex.EncodeToString(suffix[:]))
	return base + "-control", base + "-media", nil
}
