package service

import (
	"log/slog"

	"github.com/godbus/dbus/v5"
)

// ApplySetup makes the system changes the app lists from System.Setup (ids
// in the "needed" or "ask" state; signing_key also in "reboot", which
// replaces the pending request with a new code). It returns the one-time code the
// firmware asks for at the next boot when the signing key was enrolled.
// These change the boot configuration, so polkit always asks for a password.
func (s *systemIface) ApplySetup(sender dbus.Sender, ids []string) (string, *dbus.Error) {
	daemon := s.daemon
	if daemon.hw.Setup == nil {
		return "", newNotSupportedError("system setup")
	}
	items := map[string]string{}
	for _, item := range daemon.hw.Setup.Items() {
		items[item.ID] = item.State
	}
	for _, id := range ids {
		itemState, ok := items[id]
		if !ok || !(itemState == "needed" || itemState == "ask" || (id == "signing_key" && itemState == "reboot")) {
			return "", newInvalidError("%s: nothing to apply (state %q)", id, itemState)
		}
	}
	if err := daemon.authorize(sender, actionSetup); err != nil {
		return "", err
	}
	code := ""
	for _, id := range ids {
		appliedCode, err := daemon.hw.Setup.Apply(id)
		if err != nil {
			daemon.refreshSetup()
			return "", newHardwareError(err)
		}
		if appliedCode != "" {
			code = appliedCode
		}
		slog.Info("setup applied", "item", id)
	}
	daemon.refreshSetup()
	return code, nil
}

// RefreshSetup re-reads System.Setup without re-probing the hardware (Reload
// does that, NVML included, too much for every start of the app): the app
// and acerctl setup call it when Setup lists something to do, since the
// system may have changed behind acerd (DKMS builds the modules once the
// kernel headers are installed). It only reads, like a property, so no polkit.
func (s *systemIface) RefreshSetup() *dbus.Error {
	s.daemon.refreshSetup()
	return nil
}

// setupItems is the System.Setup property.
func (d *Daemon) setupItems() []map[string]dbus.Variant {
	out := []map[string]dbus.Variant{}
	if d.hw.Setup == nil {
		return out
	}
	for _, item := range d.hw.Setup.Items() {
		out = append(out, map[string]dbus.Variant{
			"id":     dbus.MakeVariant(item.ID),
			"state":  dbus.MakeVariant(item.State),
			"detail": dbus.MakeVariant(item.Detail),
		})
	}
	return out
}

func (d *Daemon) refreshSetup() { d.setProp(ifSystem, "Setup", d.setupItems()) }
