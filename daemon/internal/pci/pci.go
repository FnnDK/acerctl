// Package pci finds PCI devices in sysfs. It is apart from internal/hw, which
// links the NVIDIA library, so that the programs acerd's users run can use it.
package pci

import (
	"os"
	"path/filepath"
	"strings"
)

// NVIDIAGPU returns the sysfs directory of the NVIDIA display controller, ""
// without one. Reading its vendor and class does not wake it.
func NVIDIAGPU() string {
	devices, _ := filepath.Glob("/sys/bus/pci/devices/*")
	for _, dir := range devices {
		vendor, _ := os.ReadFile(filepath.Join(dir, "vendor"))
		class, _ := os.ReadFile(filepath.Join(dir, "class"))
		if strings.TrimSpace(string(vendor)) == "0x10de" && strings.HasPrefix(string(class), "0x03") {
			return dir
		}
	}
	return ""
}
