// Package client talks to acerd over D-Bus (docs/api-dbus.md). It is
// shared by the CLI and, later, the GUI and tray; it holds no policy of its
// own: the daemon validates and explains every refusal.
package client

import (
	"errors"
	"fmt"
	"strings"

	"github.com/godbus/dbus/v5"
)

const (
	BusName = "io.github.fnndk.Acerd1"
	ObjPath = dbus.ObjectPath("/io/github/fnndk/Acerd1")

	IfSystem    = BusName + ".System"
	IfMode      = BusName + ".Mode"
	IfFans      = BusName + ".Fans"
	IfMonitor   = BusName + ".Monitor"
	IfLighting  = BusName + ".Lighting"
	IfBattery   = BusName + ".Battery"
	IfScenarios = BusName + ".Scenarios"
	IfUpdate    = BusName + ".Update"
	// IfSimulation exists only on a daemon started with --simulate.
	IfSimulation = BusName + ".Simulation"

	errBase = BusName + ".Error."
)

// The Turbo key's refusals (the refused argument of System.TurboKeyPressed)
// and the charge they refer to, as docs/api-dbus.md documents them. acerd's
// rules decide; the tray only names them. They live here, not in the rules
// package, because that one imports the hardware layer, which links NVML.
const (
	TurboRefusedOnBattery = "battery" // Turbo needs AC
	TurboRefusedLowCharge = "charge"  // Turbo needs TurboMinPercent of charge
	// TurboMinPercent is the battery charge required for performance (Turbo)
	// on AC and, as an extra, balanced-performance on battery.
	TurboMinPercent = 40
)

// Client is a connection to the daemon.
type Client struct {
	conn   *dbus.Conn
	object dbus.BusObject
}

// Connect opens the system bus (or the session bus, for a daemon started
// with --session) and makes sure the daemon is there, starting it through
// D-Bus activation when it is installed but not running.
func Connect(useSessionBus bool) (*Client, error) {
	var conn *dbus.Conn
	var err error
	if useSessionBus {
		conn, err = dbus.ConnectSessionBus()
	} else {
		conn, err = dbus.ConnectSystemBus()
	}
	if err != nil {
		return nil, fmt.Errorf("connect to D-Bus: %w", err)
	}
	var isRunning bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, BusName).Store(&isRunning); err != nil {
		conn.Close()
		return nil, fmt.Errorf("ask D-Bus for acerd: %w", err)
	}
	if !isRunning {
		// The bus starts acerd.service (packaging/io.github.fnndk.Acerd1.service)
		// and answers once the daemon owns its name; ServiceUnknown means
		// there is no activation file, i.e. acerd is not installed.
		var reply uint32
		err := conn.BusObject().Call("org.freedesktop.DBus.StartServiceByName", 0, BusName, uint32(0)).Store(&reply)
		if err != nil {
			conn.Close()
			var dbusError dbus.Error
			if errors.As(err, &dbusError) && dbusError.Name == "org.freedesktop.DBus.Error.ServiceUnknown" {
				return nil, errors.New("acerd is not running (systemctl status acerd)")
			}
			return nil, fmt.Errorf("acerd could not be started: %v (systemctl status acerd)", err)
		}
	}
	return &Client{conn: conn, object: conn.Object(BusName, ObjPath)}, nil
}

// Close closes the connection.
func (c *Client) Close() { c.conn.Close() }

// Conn exposes the bus connection (signal subscriptions).
func (c *Client) Conn() *dbus.Conn { return c.conn }

// Property reads one property.
func (c *Client) Property(interfaceName, name string) (dbus.Variant, error) {
	var value dbus.Variant
	err := c.object.Call("org.freedesktop.DBus.Properties.Get", 0, interfaceName, name).Store(&value)
	return value, wrap(err)
}

// Properties reads every property of an interface.
func (c *Client) Properties(interfaceName string) (map[string]dbus.Variant, error) {
	var properties map[string]dbus.Variant
	err := c.object.Call("org.freedesktop.DBus.Properties.GetAll", 0, interfaceName).Store(&properties)
	return properties, wrap(err)
}

// Call invokes interfaceName.method and stores the reply in out (may be nil). It
// allows interactive polkit authentication (password dialog).
func (c *Client) Call(interfaceName, method string, out []interface{}, args ...interface{}) error {
	call := c.object.Call(interfaceName+"."+method, dbus.FlagAllowInteractiveAuthorization, args...)
	if call.Err != nil {
		return wrap(call.Err)
	}
	if len(out) > 0 {
		return wrap(call.Store(out...))
	}
	return nil
}

// Error is a refusal from the daemon with a short kind.
type Error struct {
	Kind string // NotSupported, NotAllowed, InvalidArgument, Hardware, AccessDenied, or the D-Bus name
	Msg  string
}

func (e *Error) Error() string {
	kind := map[string]string{
		"NotSupported":    "not supported",
		"NotAllowed":      "not allowed",
		"InvalidArgument": "invalid argument",
		"Hardware":        "hardware error",
		"AccessDenied":    "not authorized",
	}[e.Kind]
	if kind == "" {
		kind = e.Kind
	}
	if e.Msg == "" {
		return kind
	}
	return kind + ": " + e.Msg
}

func wrap(err error) error {
	var dbusError dbus.Error
	if errors.As(err, &dbusError) {
		kind := dbusError.Name
		switch {
		case strings.HasPrefix(dbusError.Name, errBase):
			kind = strings.TrimPrefix(dbusError.Name, errBase)
		case dbusError.Name == "org.freedesktop.DBus.Error.AccessDenied":
			kind = "AccessDenied"
		}
		message := ""
		if len(dbusError.Body) > 0 {
			message, _ = dbusError.Body[0].(string)
		}
		return &Error{Kind: kind, Msg: message}
	}
	return err
}

// WatchSignal tells each time acerd emits interfaceName.member, until stop is
// called; only signals from the owner of BusName count.
func (c *Client) WatchSignal(interfaceName, member string) (received <-chan struct{}, stop func(), err error) {
	matchOptions := []dbus.MatchOption{
		dbus.WithMatchSender(BusName),
		dbus.WithMatchObjectPath(ObjPath),
		dbus.WithMatchInterface(interfaceName),
		dbus.WithMatchMember(member),
	}
	var owner string
	if err := c.conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, BusName).Store(&owner); err != nil {
		return nil, nil, wrap(err)
	}
	if err := c.conn.AddMatchSignal(matchOptions...); err != nil {
		return nil, nil, wrap(err)
	}
	signals := make(chan *dbus.Signal, 16)
	c.conn.Signal(signals)
	out := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case signal, ok := <-signals:
				if !ok {
					return
				}
				if signal.Name == interfaceName+"."+member && signal.Sender == owner {
					select {
					case out <- struct{}{}:
					default: // one press is already waiting to be read
					}
				}
			}
		}
	}()
	stop = func() {
		_ = c.conn.RemoveMatchSignal(matchOptions...)
		c.conn.RemoveSignal(signals)
		close(done)
	}
	return out, stop, nil
}

// Subscribe starts the Monitor stream; samples arrive on the returned
// channel until stop is called.
func (c *Client) Subscribe(intervalMs uint32) (samples <-chan map[string]dbus.Variant, stop func(), err error) {
	if err := c.conn.AddMatchSignal(
		dbus.WithMatchObjectPath(ObjPath),
		dbus.WithMatchInterface(IfMonitor),
		dbus.WithMatchMember("Sample"),
	); err != nil {
		return nil, nil, err
	}
	signals := make(chan *dbus.Signal, 16)
	c.conn.Signal(signals)
	if err := c.Call(IfMonitor, "Subscribe", nil, intervalMs); err != nil {
		c.conn.RemoveSignal(signals)
		return nil, nil, err
	}
	out := make(chan map[string]dbus.Variant, 4)
	done := make(chan struct{})
	go func() {
		defer close(out)
		for {
			select {
			case <-done:
				return
			case signal := <-signals:
				if signal == nil || signal.Name != IfMonitor+".Sample" || len(signal.Body) < 1 {
					continue
				}
				if sample, ok := signal.Body[0].(map[string]dbus.Variant); ok {
					select {
					case out <- sample:
					default: // the reader is slow; drop rather than block
					}
				}
			}
		}
	}()
	stop = func() {
		_ = c.Call(IfMonitor, "Unsubscribe", nil)
		c.conn.RemoveSignal(signals)
		close(done)
	}
	return out, stop, nil
}
