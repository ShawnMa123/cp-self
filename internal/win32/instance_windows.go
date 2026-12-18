//go:build windows

package win32

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
)

// SingleInstance coordinates an isolated single-instance mutex and wake-up broadcast message
// scoped strictly to the absolute cp-self data directory.
type SingleInstance struct {
	handle    uintptr
	WakeupMsg uint32
}

// AcquireInstance acquires the named mutex for dataDir.
// If another cp-self instance is already running against the same dataDir, it broadcasts
// the wake-up message and returns (nil, true, nil).
func AcquireInstance(dataDir string) (*SingleInstance, bool, error) {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		abs = dataDir
	}
	sum := sha256.Sum256([]byte(strings.ToLower(abs)))
	tag := hex.EncodeToString(sum[:])[:12]

	mutexName := fmt.Sprintf(`Local\CpSelf_Instance_%s`, tag)
	wakeupName := fmt.Sprintf(`CpSelf_Wakeup_%s`, tag)
	wakeupMsg := RegisterWindowMessage(wakeupName)

	h, exists, err := CreateMutex(mutexName)
	if err != nil {
		return nil, false, fmt.Errorf("create instance mutex: %w", err)
	}
	if exists {
		CloseHandle(h)
		if wakeupMsg != 0 {
			PostMessage(HWND_BROADCAST, wakeupMsg, 0, 0)
		}
		return nil, true, nil
	}
	return &SingleInstance{
		handle:    h,
		WakeupMsg: wakeupMsg,
	}, false, nil
}

// Release releases the mutex handle on shutdown.
func (s *SingleInstance) Release() {
	if s != nil && s.handle != 0 {
		CloseHandle(s.handle)
		s.handle = 0
	}
}
