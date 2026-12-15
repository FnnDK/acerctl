package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/internal/ppd"
)

const minInterval = 500 * time.Millisecond

type subscriber struct {
	interval time.Duration
	stop     chan struct{}
}

// ---- io.github.fnndk.Acerd1.Monitor ----------------------------------------

type monitorIface struct{ daemon *Daemon }

// Get returns one sample.
func (m *monitorIface) Get() (map[string]dbus.Variant, *dbus.Error) {
	return toVariants(m.daemon.sampler.Sample()), nil
}

// Subscribe starts unicast Sample signals to the caller every interval_ms.
func (m *monitorIface) Subscribe(sender dbus.Sender, intervalMs uint32) *dbus.Error {
	daemon := m.daemon
	interval := time.Duration(intervalMs) * time.Millisecond
	if interval < minInterval {
		interval = minInterval
	}
	daemon.subMu.Lock()
	defer daemon.subMu.Unlock()
	if old, ok := daemon.subscribers[string(sender)]; ok {
		close(old.stop)
	}
	subscription := &subscriber{interval: interval, stop: make(chan struct{})}
	daemon.subscribers[string(sender)] = subscription
	go daemon.streamSamples(string(sender), subscription)
	slog.Debug("monitor subscribe", "sender", sender, "interval", interval)
	return nil
}

// Unsubscribe stops the caller's stream.
func (m *monitorIface) Unsubscribe(sender dbus.Sender) *dbus.Error {
	m.daemon.removeSubscriber(string(sender))
	return nil
}

func (d *Daemon) removeSubscriber(name string) {
	d.subMu.Lock()
	defer d.subMu.Unlock()
	if subscription, ok := d.subscribers[name]; ok {
		close(subscription.stop)
		delete(d.subscribers, name)
	}
}

func (d *Daemon) stopAllSubscribers() {
	d.subMu.Lock()
	defer d.subMu.Unlock()
	for name, subscription := range d.subscribers {
		close(subscription.stop)
		delete(d.subscribers, name)
	}
}

func (d *Daemon) streamSamples(destination string, subscription *subscriber) {
	ticker := time.NewTicker(subscription.interval)
	defer ticker.Stop()
	for {
		select {
		case <-subscription.stop:
			return
		case <-ticker.C:
			d.emitTo(destination, ifMonitor, "Sample", toVariants(d.sampler.Sample()))
		}
	}
}

// emitTo sends a signal to one bus name instead of broadcasting it.
func (d *Daemon) emitTo(destination, iface, member string, args ...interface{}) {
	message := &dbus.Message{
		Type: dbus.TypeSignal,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldPath:        dbus.MakeVariant(objectPath),
			dbus.FieldInterface:   dbus.MakeVariant(iface),
			dbus.FieldMember:      dbus.MakeVariant(member),
			dbus.FieldDestination: dbus.MakeVariant(destination),
		},
		Body: args,
	}
	if len(args) > 0 {
		message.Headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(args...))
	}
	if call := d.conn.Send(message, nil); call.Err != nil {
		slog.Warn("signal send failed", "dest", destination, "err", call.Err)
	}
}

// watchNameOwners drops subscribers that left the bus and picks up a PPD
// that appears after startup.
func (d *Daemon) watchNameOwners(ctx context.Context) {
	if err := d.conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
	); err != nil {
		slog.Warn("cannot watch NameOwnerChanged", "err", err)
		return
	}
	signals := make(chan *dbus.Signal, 32)
	d.conn.Signal(signals)
	// A PPD that took its name before the match was in place sent no signal.
	if d.ppd.Load() == nil && ppd.Present(d.conn) {
		go d.ppdAppeared(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case signal := <-signals:
			if signal == nil || signal.Name != "org.freedesktop.DBus.NameOwnerChanged" || len(signal.Body) < 3 {
				continue
			}
			name, _ := signal.Body[0].(string)
			newOwner, _ := signal.Body[2].(string)
			switch {
			case name == ppd.BusName && newOwner == "":
				d.setProp(ifMode, "PPD", "") // the PPD left: no sync until it is back
			case name == ppd.BusName:
				go d.ppdAppeared(ctx)
			case newOwner == "":
				d.removeSubscriber(name)
			}
		}
	}
}
