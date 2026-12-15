package service

import (
	"log/slog"

	"github.com/godbus/dbus/v5"
)

// polkit action ids (packaging/io.github.fnndk.acerd.policy).
const (
	actionControl  = "io.github.fnndk.acerd.control"
	actionSettings = "io.github.fnndk.acerd.settings"
	actionSetup    = "io.github.fnndk.acerd.setup"
	actionUpdate   = "io.github.fnndk.acerd.update"
)

type polkitSubject struct {
	Kind    string
	Details map[string]dbus.Variant
}

type polkitResult struct {
	IsAuthorized bool
	IsChallenge  bool
	Details      map[string]string
}

// authorize asks polkit whether the calling bus name may perform action.
// With --no-polkit (development on the session bus) everything is allowed.
func (d *Daemon) authorize(sender dbus.Sender, action string) *dbus.Error {
	if d.config.NoPolkit {
		return nil
	}
	subject := polkitSubject{Kind: "system-bus-name", Details: map[string]dbus.Variant{
		"name": dbus.MakeVariant(string(sender)),
	}}
	var result polkitResult
	const allowUserInteraction = uint32(1)
	err := d.conn.Object("org.freedesktop.PolicyKit1", "/org/freedesktop/PolicyKit1/Authority").
		Call("org.freedesktop.PolicyKit1.Authority.CheckAuthorization", 0,
			subject, action, map[string]string{}, allowUserInteraction, "").Store(&result)
	if err != nil {
		slog.Error("polkit check failed", "action", action, "err", err)
		return newDeniedError(action)
	}
	if !result.IsAuthorized {
		return newDeniedError(action)
	}
	return nil
}
