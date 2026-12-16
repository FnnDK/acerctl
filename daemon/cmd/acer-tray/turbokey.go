package main

import (
	"fmt"
	"sync/atomic"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/client"
	"acerctl/daemon/internal/rules"
)

// The Turbo key has no light that tells what a press did (acerd may also
// refuse Turbo), so each System.TurboKeyPressed becomes a short notification.

var turboKeyTexts = map[string][2]string{ // en, pt
	"turbo_on":           {"Turbo on", "Turbo ligado"},
	"turbo_on_body":      {"Press the Turbo key again to go back.", "Aperte a tecla Turbo de novo para voltar."},
	"turbo_off":          {"Turbo off", "Turbo desligado"},
	"mode_now":           {"Mode: %s", "Modo: %s"},
	"turbo_refused":      {"Turbo is not available now", "Turbo indisponível agora"},
	"turbo_needs_ac":     {"Turbo works only with the charger plugged in.", "O Turbo só funciona com o carregador conectado."},
	"turbo_needs_charge": {"Turbo needs at least %d %% battery.", "O Turbo precisa de pelo menos %d %% de bateria."},
}

func init() { // one texts table for translate()
	for key, pair := range turboKeyTexts {
		texts[key] = pair
	}
}

// turboNotification is the id of the last Turbo key notification: the next
// press replaces it instead of stacking another one.
var turboNotification atomic.Uint32

// announceTurboKey shows what a Turbo key press did (the signal's action,
// mode and refusal).
func (a *agent) announceTurboKey(body []interface{}) {
	if len(body) != 3 {
		return
	}
	action, _ := body[0].(string)
	mode, _ := body[1].(string)
	refused, _ := body[2].(string)
	title, text := turboKeyMessage(action, mode, refused)
	hints := map[string]dbus.Variant{"transient": dbus.MakeVariant(true)}
	var id uint32
	err := a.sessionBus.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").
		Call("org.freedesktop.Notifications.Notify", 0, brand.Name, turboNotification.Load(),
			brand.AppID, title, text, []string{}, hints, int32(3000)).Store(&id)
	if err == nil {
		turboNotification.Store(id)
	}
}

func turboKeyMessage(action, mode, refused string) (title, body string) {
	switch {
	case refused == rules.RefusedOnBattery:
		return translate("turbo_refused"), translate("turbo_needs_ac")
	case refused != "":
		return translate("turbo_refused"), fmt.Sprintf(translate("turbo_needs_charge"), rules.TurboMinPercent)
	case action == "turbo" && mode == "performance":
		return translate("turbo_on"), translate("turbo_on_body")
	case action == "turbo":
		return translate("turbo_off"), fmt.Sprintf(translate("mode_now"), profileName(mode))
	default: // cycle
		return fmt.Sprintf(translate("mode_now"), profileName(mode)), ""
	}
}

// hasTurboKey reports whether acerd has seen this laptop's Turbo key, whose
// presses the agent announces.
func hasTurboKey(daemonClient *client.Client) bool {
	property, err := daemonClient.Property(client.IfSystem, "Capabilities")
	if err != nil {
		return false
	}
	isSeen, _ := client.PlainMap(property)["turbo_key"].(bool)
	return isSeen
}
