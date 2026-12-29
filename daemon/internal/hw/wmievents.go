package hw

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// acerEventGUID is the WMI event of Acer laptops: the Fn hotkeys, AC changes
// and the gaming keys (the Turbo / mode key) all arrive there, and acer_wmi
// holds its handler (docs/firmware-wmi.md §14).
const acerEventGUID = "676AA15E-6A47-4D9F-A2CC-1E6D18D14026"

// WMIEvents tells when the firmware sent an event on acerEventGUID. What
// the event was stays with acer_wmi, which consumes its payload: a Turbo key
// press is told apart by the platform_profile change acer_wmi makes with it.
type WMIEvents interface {
	// Watch delivers a token per event; the channel closes when watching
	// stops (ctx done or a socket error). Nil when events cannot be watched.
	Watch(ctx context.Context) <-chan struct{}
}

// acpiWMIEvents follows the copy of each WMI event that the WMI core sends
// on the "acpi_event" generic netlink family (acpi_bus_generate_netlink_event
// in wmi_notify_device): class "wmi", the PNP0C14 device holding the GUID
// and its notification id. Every reader gets it; no handler is taken from
// acer_wmi.
type acpiWMIEvents struct {
	busID    string // the PNP0C14 device, e.g. PNP0C14:00
	notifyID uint32 // the _WED notification of the GUID, 0xBC on the ANV15-52
}

// probeWMIEvents finds the device and notification id of acerEventGUID;
// nil when the machine does not have it.
func probeWMIEvents() WMIEvents {
	for _, devicePath := range glob("/sys/bus/wmi/devices/" + acerEventGUID + "*") {
		text, err := readStr(devicePath + "/notify_id") // hex, "BC"
		if err != nil {
			continue
		}
		notifyID, err := strconv.ParseUint(text, 16, 8)
		if err != nil {
			continue
		}
		// .../PNP0C14:00/wmi_bus/wmi_bus-PNP0C14:00/676AA15E-...-0
		target, err := filepath.EvalSymlinks(rooted(devicePath))
		if err != nil {
			continue
		}
		for _, element := range strings.Split(target, "/") {
			if strings.HasPrefix(element, "PNP0C14:") {
				return &acpiWMIEvents{busID: element, notifyID: uint32(notifyID)}
			}
		}
	}
	return nil
}

// Generic netlink names and layout of the ACPI events (include/acpi/acpi_bus.h,
// drivers/acpi/event.c).
const (
	acpiEventFamily    = "acpi_event"
	acpiEventGroup     = "acpi_mc_group"
	acpiEventAttribute = 1  // ACPI_GENL_ATTR_EVENT
	acpiEventSize      = 44 // struct acpi_genl_event: class[20], bus_id[15], pad, type u32, data u32
	genlHeaderSize     = 4  // struct genlmsghdr
	nlaTypeMask        = 0x3fff
)

func (e *acpiWMIEvents) Watch(ctx context.Context) <-chan struct{} {
	if Root != "" { // a fixture tree sends no events
		return nil
	}
	fd, err := joinACPIEvents()
	if err != nil {
		slog.Warn("wmi events: cannot listen", "err", err)
		return nil
	}
	events := make(chan struct{}, 1)
	go func() {
		defer close(events)
		defer unix.Close(fd)
		buffer := make([]byte, 8192)
		for ctx.Err() == nil {
			n, _, err := unix.Recvfrom(fd, buffer, 0)
			if err != nil {
				// EAGAIN: the receive timeout, to look at ctx again
				if err == unix.EAGAIN || err == unix.EINTR || err == unix.ENOBUFS {
					continue
				}
				if ctx.Err() == nil {
					slog.Warn("wmi events: recv failed", "err", err)
				}
				return
			}
			for _, message := range netlinkMessages(buffer[:n]) {
				if e.matches(message.payload) {
					select {
					case events <- struct{}{}:
					default:
					}
				}
			}
		}
	}()
	slog.Info("wmi events: watching", "guid", acerEventGUID, "device", e.busID, "notify_id", fmt.Sprintf("0x%02X", e.notifyID))
	return events
}

// matches reports whether a generic netlink message (genlmsghdr and
// attributes) is an ACPI event of the watched WMI notification.
func (e *acpiWMIEvents) matches(message []byte) bool {
	if len(message) < genlHeaderSize {
		return false
	}
	event, ok := netlinkAttributes(message[genlHeaderSize:])[acpiEventAttribute]
	if !ok || len(event) < acpiEventSize {
		return false
	}
	return cString(event[0:20]) == "wmi" && cString(event[20:35]) == e.busID &&
		binary.NativeEndian.Uint32(event[36:40]) == e.notifyID
}

// joinACPIEvents opens a generic netlink socket subscribed to the ACPI
// event group.
func joinACPIEvents() (int, error) {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_GENERIC)
	if err != nil {
		return -1, fmt.Errorf("socket: %w", err)
	}
	// Closing the socket does not wake a blocked read: time reads out instead.
	err = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 1})
	var group uint32
	if err == nil {
		group, err = resolveGroup(fd, acpiEventFamily, acpiEventGroup)
	}
	if err == nil {
		err = unix.SetsockoptInt(fd, unix.SOL_NETLINK, unix.NETLINK_ADD_MEMBERSHIP, int(group))
	}
	if err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

// resolveGroup asks the generic netlink controller for the id of a
// family's multicast group.
func resolveGroup(fd int, family, group string) (uint32, error) {
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return 0, fmt.Errorf("bind: %w", err)
	}
	name := append([]byte(family), 0)
	attributeSize := unix.SizeofNlAttr + len(name)
	request := make([]byte, unix.SizeofNlMsghdr+genlHeaderSize+align4(attributeSize))
	binary.NativeEndian.PutUint32(request[0:], uint32(len(request)))
	binary.NativeEndian.PutUint16(request[4:], unix.GENL_ID_CTRL)
	binary.NativeEndian.PutUint16(request[6:], unix.NLM_F_REQUEST)
	binary.NativeEndian.PutUint32(request[8:], 1) // sequence
	header := request[unix.SizeofNlMsghdr:]
	header[0], header[1] = unix.CTRL_CMD_GETFAMILY, 1 // command, version
	attribute := header[genlHeaderSize:]
	binary.NativeEndian.PutUint16(attribute[0:], uint16(attributeSize))
	binary.NativeEndian.PutUint16(attribute[2:], unix.CTRL_ATTR_FAMILY_NAME)
	copy(attribute[unix.SizeofNlAttr:], name)
	if err := unix.Sendto(fd, request, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return 0, fmt.Errorf("ask for %s: %w", family, err)
	}
	buffer := make([]byte, 8192)
	n, _, err := unix.Recvfrom(fd, buffer, 0)
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", family, err)
	}
	messages := netlinkMessages(buffer[:n])
	if len(messages) == 0 {
		return 0, fmt.Errorf("read %s: malformed answer", family)
	}
	message := messages[0]
	if message.kind == unix.NLMSG_ERROR {
		if len(message.payload) >= 4 {
			if errno := int32(binary.NativeEndian.Uint32(message.payload)); errno < 0 {
				return 0, fmt.Errorf("family %s: %w", family, unix.Errno(-errno))
			}
		}
		return 0, fmt.Errorf("family %s: error answer", family)
	}
	if len(message.payload) < genlHeaderSize {
		return 0, fmt.Errorf("read %s: short answer", family)
	}
	groups := netlinkAttributes(message.payload[genlHeaderSize:])[unix.CTRL_ATTR_MCAST_GROUPS]
	for _, entry := range netlinkAttributes(groups) {
		fields := netlinkAttributes(entry)
		id := fields[unix.CTRL_ATTR_MCAST_GRP_ID]
		if cString(fields[unix.CTRL_ATTR_MCAST_GRP_NAME]) == group && len(id) >= 4 {
			return binary.NativeEndian.Uint32(id), nil
		}
	}
	return 0, errors.New("no multicast group " + group + " in " + family)
}

// netlinkMessage is one message of a netlink datagram: its type and what
// follows the header.
type netlinkMessage struct {
	kind    uint16
	payload []byte
}

// netlinkMessages splits a netlink datagram into its messages.
func netlinkMessages(data []byte) []netlinkMessage {
	var messages []netlinkMessage
	for len(data) >= unix.SizeofNlMsghdr {
		size := int(binary.NativeEndian.Uint32(data[0:]))
		if size < unix.SizeofNlMsghdr || size > len(data) {
			break
		}
		messages = append(messages, netlinkMessage{kind: binary.NativeEndian.Uint16(data[4:]), payload: data[unix.SizeofNlMsghdr:size]})
		if align4(size) >= len(data) {
			break
		}
		data = data[align4(size):]
	}
	return messages
}

// netlinkAttributes splits a run of netlink attributes by type (the last
// one wins; nested lists are keyed by their index).
func netlinkAttributes(data []byte) map[uint16][]byte {
	attributes := map[uint16][]byte{}
	for len(data) >= unix.SizeofNlAttr {
		size := int(binary.NativeEndian.Uint16(data[0:]))
		if size < unix.SizeofNlAttr || size > len(data) {
			break
		}
		attributes[binary.NativeEndian.Uint16(data[2:])&nlaTypeMask] = data[unix.SizeofNlAttr:size]
		if align4(size) >= len(data) {
			break
		}
		data = data[align4(size):]
	}
	return attributes
}

func align4(size int) int { return (size + 3) &^ 3 }

// cString is a NUL-terminated string in a fixed-size field.
func cString(field []byte) string {
	if end := strings.IndexByte(string(field), 0); end >= 0 {
		return string(field[:end])
	}
	return string(field)
}

// WatchTurboKey prints each event of acerEventGUID with the thermal profile
// before it, right after it (acer_wmi's change) and a second later (what a
// running acerd made of it), until ctx is done: how a Predator owner tells
// how the Turbo key arrives (docs/firmware-wmi.md §14). It needs no root.
func WatchTurboKey(ctx context.Context, output io.Writer) error {
	events := probeWMIEvents()
	if events == nil {
		return errors.New("this machine has no Acer WMI event (" + acerEventGUID + ")")
	}
	tokens := events.Watch(ctx)
	if tokens == nil {
		return errors.New("cannot listen to the ACPI netlink events")
	}
	profilePath := acerProfilePath()
	readProfile := func() string {
		if profile, err := readStr(profilePath); err == nil {
			return profile
		}
		return "-"
	}
	profile := readProfile()
	fmt.Fprintf(output, "profile %s; press the Turbo key a few times, Ctrl-C to stop\n", profile)
	for range tokens {
		atEvent := readProfile()
		eventTime := time.Now()
		time.Sleep(time.Second)
		later := readProfile()
		fmt.Fprintf(output, "%s  Acer WMI event  profile %s -> %s (acer_wmi), %s a second later\n",
			eventTime.Format("15:04:05.000"), profile, atEvent, later)
		profile = later
	}
	return nil
}
