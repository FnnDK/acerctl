// Package ppd is a small client of net.hadess.PowerProfiles (tuned-ppd or
// power-profiles-daemon), used to keep its ActiveProfile close to the Acer
// mode and to notice profile changes made elsewhere (docs/api-dbus.md §11).
package ppd

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
)

// BusName is the well-known name both PPD implementations own.
const BusName = "net.hadess.PowerProfiles"

const (
	objectPath    = "/net/hadess/PowerProfiles"
	interfaceName = "net.hadess.PowerProfiles"
)

// Client talks to the PPD on the same bus as the daemon.
type Client struct {
	conn   *dbus.Conn
	object dbus.BusObject
	// Provider names the program that owned the name at Connect, e.g. tuned-ppd.
	Provider string
}

// Connect returns nil when no PPD owns the name on the bus.
func Connect(conn *dbus.Conn) *Client {
	var owner string
	if err := conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, BusName).Store(&owner); err != nil {
		slog.Info("no power-profiles-daemon on the bus; PPD sync starts when one appears")
		return nil
	}
	providerName := provider(conn, owner)
	slog.Info("power-profiles-daemon found", "owner", owner, "provider", providerName)
	return &Client{conn: conn, object: conn.Object(BusName, objectPath), Provider: providerName}
}

// ProviderName names the program that owns the name now, "" when none does.
func ProviderName(conn *dbus.Conn) string {
	var owner string
	if conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, BusName).Store(&owner) != nil {
		return ""
	}
	return provider(conn, owner)
}

// provider reads the owner's process name; the bus name when it cannot.
func provider(conn *dbus.Conn, owner string) string {
	var pid uint32
	if conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, owner).Store(&pid) != nil {
		return BusName
	}
	commBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	name := strings.TrimSpace(string(commBytes))
	if err != nil || name == "" {
		return BusName
	}
	// comm keeps 15 characters (power-profiles-daemon -> power-profiles-)
	if len(name) == 15 {
		if cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)); err == nil {
			if argv0 := filepath.Base(strings.SplitN(string(cmdline), "\x00", 2)[0]); strings.HasPrefix(argv0, name) {
				name = argv0
			}
		}
	}
	return name
}

// Present reports whether a PPD owns the name, without logging.
func Present(conn *dbus.Conn) bool {
	var hasOwner bool
	err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, BusName).Store(&hasOwner)
	return err == nil && hasOwner
}

// Active returns the current PPD profile.
func (c *Client) Active() (string, error) {
	variant, err := c.object.GetProperty(interfaceName + ".ActiveProfile")
	if err != nil {
		return "", err
	}
	profile, _ := variant.Value().(string)
	return profile, nil
}

// Set changes the PPD profile; it is a no-op when already equal.
func (c *Client) Set(profile string) error {
	if current, err := c.Active(); err == nil && current == profile {
		return nil
	}
	return c.object.Call("org.freedesktop.DBus.Properties.Set", 0, interfaceName, "ActiveProfile", dbus.MakeVariant(profile)).Err
}

// Watch reports ActiveProfile changes on the returned channel, which holds
// only the latest one: a value not read yet is replaced by a newer one. A
// reader that is busy (a slow tuned switch) must not find a backlog of old
// profiles when it comes back, only that the profile changed and to what.
func (c *Client) Watch() (<-chan string, error) {
	if err := c.conn.AddMatchSignal(
		dbus.WithMatchObjectPath(objectPath),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
		dbus.WithMatchMember("PropertiesChanged"),
	); err != nil {
		return nil, err
	}
	signals := make(chan *dbus.Signal, 16)
	c.conn.Signal(signals)
	out := make(chan string, 1)
	go func() {
		for signal := range signals {
			if signal.Path != objectPath || len(signal.Body) < 2 {
				continue
			}
			if name, _ := signal.Body[0].(string); name != interfaceName {
				continue
			}
			changed, _ := signal.Body[1].(map[string]dbus.Variant)
			if variant, ok := changed["ActiveProfile"]; ok {
				if profile, ok := variant.Value().(string); ok {
					latest(out, profile)
				}
			}
		}
	}()
	return out, nil
}

// latest puts profile in the one-slot channel channel, dropping a value not read yet.
// Only one goroutine may send on channel.
func latest(channel chan string, profile string) {
	for {
		select {
		case channel <- profile:
			return
		default:
		}
		select {
		case <-channel:
		default:
		}
	}
}
