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

// The USB keyboard (Chicony 04F2:0117, docs/firmware-wmi.md §11) of the
// PH16-71, after predator-sense's keyboard_rgb.rs, and of the Helios 300
// PH317-56, after an owner's capture: three 8-byte feature reports on the
// hidraw node of its lighting interface, the one whose report descriptor
// starts with the vendor page 0xFF02. The two differ in the bytes of
// usbKeyboardCommands.
const usbKeyboardHIDID = "0003:000004F2:00000117"

// usbKeyboardCommands are the bytes of the three reports that depend on the
// laptop, and the device they make.
type usbKeyboardCommands struct {
	device      LightDevice
	reset       byte
	colorSlot   byte // where the 0x14 report stores the colour
	control     byte
	color       byte // the effect shows the colour of that slot
	noDirection byte // sent for the effects that take none
}

var ph16Commands = usbKeyboardCommands{device: usbKeyboardDevice, reset: 0xb1, colorSlot: 0, control: 0x02, color: 0x01, noDirection: 1}

// ph317Commands leave out spot and fireball, which the capture does not
// have, and lightning and heartbeat, which it describes as other effects.
var ph317Commands = usbKeyboardCommands{device: ph317KeyboardDevice, reset: 0x3a, colorSlot: 1, control: 0x04, color: 0x02, noDirection: 0}

// unknownUSBKeyboardSeries are the other Helios 300, as letters and digits
// of the product name: nobody has published which commands they take.
var unknownUSBKeyboardSeries = map[string]bool{"PH315": true, "PH317": true}

// usbKeyboardCommandsFor returns the commands of the USB keyboard of the
// laptop named product, false when they are unknown and it must not be
// driven. The name decides because the USB ID is the same on all of them.
func usbKeyboardCommandsFor(product string) (usbKeyboardCommands, bool) {
	if strings.Contains(product, "PH317-56") {
		return ph317Commands, true
	}
	match := modelCode.FindStringSubmatch(product)
	if match != nil && unknownUSBKeyboardSeries[match[1]+match[2]] {
		return usbKeyboardCommands{}, false
	}
	return ph16Commands, true
}

var usbKeyboardDescriptorPrefix = []byte{0x06, 0x02, 0xff}

var usbKeyboardDevice = LightDevice{ID: "keyboard", Effects: []string{"static", "breathing", "wave", "snake", "ripple", "rainbow", "rain",
	"lightning", "spot", "stars", "fireball", "snow", "heartbeat"}, Speed: Range{1, 9}, Directions: leftRight}

var ph317KeyboardDevice = LightDevice{ID: "keyboard", Effects: []string{"static", "breathing", "wave", "snake", "ripple", "rainbow", "rain",
	"stars", "snow"}, Speed: Range{1, 9}, Directions: leftRight}

var usbEffectCodes = map[string]byte{"static": 0x01, "breathing": 0x02, "wave": 0x03, "snake": 0x05, "ripple": 0x06, "rainbow": 0x08,
	"rain": 0x0a, "lightning": 0x12, "spot": 0x25, "stars": 0x26, "fireball": 0x27, "snow": 0x28, "heartbeat": 0x29}

// usbDirectionCodes follow keyboard_rgb.rs, where 1 is right and 2 left.
var usbDirectionCodes = map[string]byte{"right": 1, "left": 2}

const (
	usbBrightnessMax = 0x32 // the controller's own scale
	usbSpeedSlowest  = 9    // on the wire 1 is the fastest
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

// reports are the reset, the colour and the effect for a normalized state.
func (c usbKeyboardCommands) reports(state LightState) []featureReport {
	var red, green, blue byte
	if color := wireColor(state); len(color) == 6 {
		_, _ = fmt.Sscanf(color, "%02x%02x%02x", &red, &green, &blue)
	}
	speed := byte((usbSpeedSlowest + 1) / 2)
	if state.Speed > 0 {
		speed = byte(usbSpeedSlowest + 1 - state.Speed)
	}
	direction := c.noDirection
	if code, ok := usbDirectionCodes[state.Direction]; ok {
		direction = code
	}
	brightness := byte(state.Brightness * usbBrightnessMax / 100)
	return []featureReport{
		sealReport([7]byte{c.reset}),
		sealReport([7]byte{0x14, 0, c.colorSlot, red, green, blue, 0}),
		sealReport([7]byte{0x08, c.control, usbEffectCodes[state.Effect], speed, brightness, c.color, direction}),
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
	mu       sync.Mutex // one state's reports never interleave with another's
	node     string
	commands usbKeyboardCommands
	send     func(node string, reports []featureReport) error
}

func newUSBKeyboard(node string, commands usbKeyboardCommands) *usbKeyboard {
	return &usbKeyboard{node: node, commands: commands, send: sendFeatureReports}
}

func (k *usbKeyboard) device() LightDevice { return k.commands.device }

func (k *usbKeyboard) get() (LightState, error) { return LightState{}, ErrNoReadback }

func (k *usbKeyboard) set(state LightState, _ bool) error {
	reports := k.commands.reports(state)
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
