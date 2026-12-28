package hw

import (
	"bytes"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The PH16-71's USB keyboard (Chicony 04F2:0117, docs/firmware-wmi.md §11),
// after predator-sense's keyboard_rgb.rs: three 8-byte feature reports on
// the hidraw node of its lighting interface, the one whose report
// descriptor starts with the vendor page 0xFF02. The same USB ID is also
// the Helios 300's keyboard, which takes another command family
// (hasOtherUSBKeyboard).
const usbKeyboardHIDID = "0003:000004F2:00000117"

// otherUSBKeyboardSeries are the Helios 300 series, as letters and digits of
// the product name. Their keyboard shares usbKeyboardHIDID but takes the
// older "08 00 .. BE" commands (predator-sense), so it is never driven.
// Nothing in the USB ID tells the two apart; the name only blocks here.
var otherUSBKeyboardSeries = map[string]bool{"PH315": true, "PH317": true}

// hasOtherUSBKeyboard says whether the USB keyboard of the laptop named
// product takes other commands than the ones here.
func hasOtherUSBKeyboard(product string) bool {
	match := modelCode.FindStringSubmatch(product)
	return match != nil && otherUSBKeyboardSeries[match[1]+match[2]]
}

var usbKeyboardDescriptorPrefix = []byte{0x06, 0x02, 0xff}

var usbKeyboardDevice = LightDevice{ID: "keyboard", Effects: []string{"static", "breathing", "wave", "snake", "ripple", "rainbow", "rain",
	"lightning", "spot", "stars", "fireball", "snow", "heartbeat"}, Speed: Range{1, 9}, Directions: leftRight}

var usbEffectCodes = map[string]byte{"static": 0x01, "breathing": 0x02, "wave": 0x03, "snake": 0x05, "ripple": 0x06, "rainbow": 0x08,
	"rain": 0x0a, "lightning": 0x12, "spot": 0x25, "stars": 0x26, "fireball": 0x27, "snow": 0x28, "heartbeat": 0x29}

// usbDirectionCodes follow keyboard_rgb.rs, where 1 is right and 2 left.
var usbDirectionCodes = map[string]byte{"right": 1, "left": 2}

const (
	usbBrightnessMax   = 0x32 // the controller's own scale
	usbSpeedSlowest    = 9    // on the wire 1 is the fastest
	usbColorFromPacket = 0x01 // the effect shows the colour of the 0x14 report
)

// featureReport is one feature report without its report number.
type featureReport [8]byte

// sealReport appends the checksum the controller's software sends: the
// complement of the sum of the other bytes.
func sealReport(head [7]byte) featureReport {
	var report featureReport
	var sum byte
	for i, value := range head {
		report[i] = value
		sum += value
	}
	report[7] = ^sum
	return report
}

// usbKeyboardReports are the reset, the colour and the effect for a
// normalized state.
func usbKeyboardReports(state LightState) []featureReport {
	var red, green, blue byte
	if color := wireColor(state); len(color) == 6 {
		_, _ = fmt.Sscanf(color, "%02x%02x%02x", &red, &green, &blue)
	}
	speed := byte((usbSpeedSlowest + 1) / 2)
	if state.Speed > 0 {
		speed = byte(usbSpeedSlowest + 1 - state.Speed)
	}
	direction := usbDirectionCodes["right"]
	if code, ok := usbDirectionCodes[state.Direction]; ok {
		direction = code
	}
	brightness := byte(state.Brightness * usbBrightnessMax / 100)
	return []featureReport{
		sealReport([7]byte{0xb1}),
		sealReport([7]byte{0x14, 0, 0, red, green, blue, 0}),
		sealReport([7]byte{0x08, 0x02, usbEffectCodes[state.Effect], speed, brightness, usbColorFromPacket, direction}),
	}
}

// findUSBKeyboard is the /dev node of the keyboard's lighting interface, ""
// when there is none.
func findUSBKeyboard() string {
	for _, dir := range glob("/sys/class/hidraw/hidraw*") {
		uevent, err := readFile(filepath.Join(dir, "device/uevent"))
		if err != nil || !hasHIDID(string(uevent), usbKeyboardHIDID) {
			continue
		}
		descriptor, err := readFile(filepath.Join(dir, "device/report_descriptor"))
		if err == nil && bytes.HasPrefix(descriptor, usbKeyboardDescriptorPrefix) {
			return "/dev/" + filepath.Base(dir)
		}
	}
	return ""
}

func hasHIDID(uevent, id string) bool {
	for _, line := range strings.Split(uevent, "\n") {
		if value, ok := strings.CutPrefix(line, "HID_ID="); ok && strings.EqualFold(value, id) {
			return true
		}
	}
	return false
}

// usbKeyboard writes the keyboard's hidraw node; it cannot be read back.
type usbKeyboard struct {
	mu   sync.Mutex // one state's reports never interleave with another's
	node string
	send func(node string, reports []featureReport) error
}

func newUSBKeyboard(node string) *usbKeyboard {
	return &usbKeyboard{node: node, send: sendFeatureReports}
}

func (k *usbKeyboard) device() LightDevice { return usbKeyboardDevice }

func (k *usbKeyboard) get() (LightState, error) { return LightState{}, ErrNoReadback }

func (k *usbKeyboard) set(state LightState, _ bool) error {
	reports := usbKeyboardReports(state)
	if DryRun {
		slog.Info("dry-run: skip hidraw write", "node", k.node, "reports", fmt.Sprintf("% x", reports))
		return nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.send(k.node, reports)
}

// hidiocsfeature is HIDIOCSFEATURE(length) of linux/hidraw.h:
// _IOC(_IOC_READ|_IOC_WRITE, 'H', 0x06, length).
func hidiocsfeature(length int) uintptr {
	return uintptr(3<<30 | length<<16 | 'H'<<8 | 0x06)
}

// sendFeatureReports sends each report behind report number 0, as hidapi
// does for a device without numbered reports.
func sendFeatureReports(node string, reports []featureReport) error {
	fd, err := unix.Open(rooted(node), unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", node, err)
	}
	defer unix.Close(fd)
	for _, report := range reports {
		buffer := append([]byte{0}, report[:]...)
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), hidiocsfeature(len(buffer)), uintptr(unsafe.Pointer(&buffer[0])))
		if errno != 0 {
			return fmt.Errorf("%s: feature report % x: %w", node, report, errno)
		}
	}
	return nil
}
