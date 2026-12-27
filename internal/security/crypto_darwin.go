//go:build darwin

package security

import (
	"os/exec"
	"strings"
	"sync"
)

var (
	darwinMachOnce sync.Once
	darwinMachID   string
)

func getPlatformMachineID() string {
	darwinMachOnce.Do(func() {
		out, err := exec.Command("ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
		if err != nil {
			return
		}
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, "IOPlatformUUID") {
				parts := strings.Split(line, `"`)
				if len(parts) >= 4 {
					darwinMachID = strings.TrimSpace(parts[3])
					return
				}
			}
		}
	})
	return darwinMachID
}
