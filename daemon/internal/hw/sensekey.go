package hw

import (
	"context"
	"encoding/binary"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	senseKeyboardName = "AT Translated Set 2 keyboard"
	senseKeyScancode  = 0xF5
	evKey             = 1
	keyProg1          = 148        // scancode 0xF5 mapped by systemd hwdb
	inputEventSize    = 24         // struct input_event on 64-bit (timeval 16 + type 2 + code 2 + value 4)
	eviocgkeycode     = 0x80084504 // _IOR('E', 0x04, unsigned int[2])
)

// senseKeyMapped reports whether the keyboard at devicePath maps scancode 0xF5 to
// KEY_PROG1. systemd's hwdb does that only on models with the NitroSense /
// PredatorSense button; elsewhere 0xF5 is a generic Acer key (the Aspire
// AG15-71P gets KEY_PRESENTATION), so the internal keyboard alone says nothing.
func senseKeyMapped(devicePath string) bool {
	if file, err := os.Open(rooted(devicePath)); err == nil {
		defer file.Close()
		entry := [2]uint32{senseKeyScancode, 0} // scancode, keycode
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, file.Fd(), eviocgkeycode, uintptr(unsafe.Pointer(&entry[0])))
		if errno == 0 {
			return entry[1] == keyProg1
		}
	}
	// No access to the device (development on the session bus): the property
	// udev set from the hwdb.
	devnum, err := readStr("/sys/class/input/" + filepath.Base(devicePath) + "/dev")
	if err != nil {
		return false
	}
	udevData, err := readFile("/run/udev/data/c" + devnum)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(udevData), "\n") {
		if strings.EqualFold(line, "E:KEYBOARD_KEY_f5=prog1") {
			return true
		}
	}
	return false
}

// senseKeyDevice returns the /dev/input/eventN of the internal keyboard.
func senseKeyDevice() string {
	for _, namePath := range glob("/sys/class/input/event*/device/name") {
		if name, err := readStr(namePath); err == nil && name == senseKeyboardName {
			return "/dev/input/" + filepath.Base(filepath.Dir(filepath.Dir(namePath)))
		}
	}
	return ""
}

// WatchSenseKey calls onPress on every press of KEY_PROG1 on the internal
// keyboard. It never grabs the device (the desktop keeps receiving the key)
// and reopens it if it goes away.
func WatchSenseKey(ctx context.Context, onPress func()) {
	if Root != "" { // a fixture tree has no input device to read
		return
	}
	buffer := make([]byte, inputEventSize*8)
	for ctx.Err() == nil {
		devicePath := senseKeyDevice()
		if devicePath == "" {
			slog.Warn("sense key: internal keyboard not found, retrying in 30 s")
			sleepCtx(ctx, 30*time.Second)
			continue
		}
		file, err := os.Open(devicePath)
		if err != nil {
			slog.Warn("sense key: open failed", "dev", devicePath, "err", err)
			sleepCtx(ctx, 30*time.Second)
			continue
		}
		slog.Info("sense key: watching", "dev", devicePath)
		go func() { <-ctx.Done(); file.Close() }()
		for ctx.Err() == nil {
			bytesRead, err := file.Read(buffer)
			if err != nil {
				slog.Warn("sense key: read failed, reopening", "err", err)
				break
			}
			for offset := 0; offset+inputEventSize <= bytesRead; offset += inputEventSize {
				eventType := binary.LittleEndian.Uint16(buffer[offset+16:])
				code := binary.LittleEndian.Uint16(buffer[offset+18:])
				value := int32(binary.LittleEndian.Uint32(buffer[offset+20:]))
				if eventType == evKey && code == keyProg1 && value == 1 {
					onPress()
				}
			}
		}
		file.Close()
		sleepCtx(ctx, 2*time.Second)
	}
}

func sleepCtx(ctx context.Context, duration time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(duration):
	}
}
