package rules

import (
	"reflect"
	"testing"

	"acerctl/daemon/client"
	"acerctl/daemon/internal/hw"
)

var anv15 = []string{"low-power", "quiet", "balanced", "balanced-performance"}
var withTurbo = []string{"low-power", "quiet", "balanced", "balanced-performance", "performance"}

func TestAllowed(t *testing.T) {
	cases := []struct {
		name      string
		supported []string
		power     hw.Power
		allowed   []string
		extras    []string
	}{
		{"ac no turbo", anv15, hw.Power{Source: "ac", Percent: 90}, []string{"quiet", "balanced", "balanced-performance"}, nil},
		{"ac turbo full", withTurbo, hw.Power{Source: "ac", Percent: 90}, []string{"quiet", "balanced", "balanced-performance", "performance"}, nil},
		{"ac turbo low", withTurbo, hw.Power{Source: "ac", Percent: 39}, []string{"quiet", "balanced", "balanced-performance"}, nil},
		{"battery high", anv15, hw.Power{Source: "battery", Percent: 80}, []string{"low-power", "balanced", "balanced-performance"}, []string{"balanced-performance"}},
		{"battery low", anv15, hw.Power{Source: "battery", Percent: 30}, []string{"low-power", "balanced"}, nil},
	}
	for _, testCase := range cases {
		gotAllowed, gotExtras := Allowed(testCase.supported, testCase.power)
		if !reflect.DeepEqual(gotAllowed, testCase.allowed) || !reflect.DeepEqual(gotExtras, testCase.extras) {
			t.Errorf("%s: got %v %v, want %v %v", testCase.name, gotAllowed, gotExtras, testCase.allowed, testCase.extras)
		}
	}
}

func TestNext(t *testing.T) {
	allowed := []string{"quiet", "balanced", "balanced-performance"}
	if got := Next(allowed, "balanced-performance"); got != "quiet" {
		t.Errorf("wrap: %s", got)
	}
	if got := Next(allowed, "low-power"); got != "quiet" {
		t.Errorf("not allowed: %s", got)
	}
}

func TestPPD(t *testing.T) {
	ac := hw.Power{Source: "ac", Percent: 90}
	bat := hw.Power{Source: "battery", Percent: 90}
	batLow := hw.Power{Source: "battery", Percent: 20}
	cases := []struct {
		ppd       string
		power     hw.Power
		supported []string
		want      string
	}{
		{PPDPowerSaver, ac, anv15, "quiet"},
		{PPDPowerSaver, bat, anv15, "low-power"},
		{PPDPerformance, ac, anv15, "balanced-performance"},
		{PPDPerformance, ac, withTurbo, "performance"},
		{PPDPerformance, bat, anv15, "balanced-performance"},
		{PPDPerformance, batLow, anv15, "balanced"},
		{PPDBalanced, bat, anv15, "balanced"},
	}
	for _, testCase := range cases {
		allowed, _ := Allowed(testCase.supported, testCase.power)
		if got := FromPPD(testCase.ppd, testCase.power, allowed); got != testCase.want {
			t.Errorf("FromPPD(%s, %v) = %s, want %s", testCase.ppd, testCase.power, got, testCase.want)
		}
	}
	// The processor's modes: all allowed on either source, no quiet.
	if got := FromPPD(PPDPowerSaver, ac, []string{"low-power", "balanced", "balanced-performance"}); got != "low-power" {
		t.Errorf("power-saver on AC with the processor's modes = %s, want low-power", got)
	}
	for mode, want := range map[string]string{"low-power": PPDPowerSaver, "quiet": PPDPowerSaver,
		"balanced": PPDBalanced, "balanced-performance": PPDPerformance, "performance": PPDPerformance} {
		if got := NearestPPD(mode); got != want {
			t.Errorf("NearestPPD(%s) = %s", mode, got)
		}
	}
	// A third party writing low-power on AC becomes quiet.
	allowed, _ := Allowed(anv15, ac)
	if got := FromExternal("low-power", ac, allowed); got != "quiet" {
		t.Errorf("FromExternal low-power on ac = %s", got)
	}
}

func TestToggleTurbo(t *testing.T) {
	onAC := hw.Power{Source: "ac", Percent: 90}
	acAllowed, _ := Allowed(withTurbo, onAC)
	lowCharge := hw.Power{Source: "ac", Percent: 39}
	lowAllowed, _ := Allowed(withTurbo, lowCharge)
	onBattery := hw.Power{Source: "battery", Percent: 80}
	batteryAllowed, _ := Allowed(withTurbo, onBattery)
	cases := []struct {
		name, current, back string
		power               hw.Power
		allowed             []string
		target, refusal     string
	}{
		{"on", "quiet", "quiet", onAC, acAllowed, "performance", ""},
		{"off goes back", "performance", "quiet", onAC, acAllowed, "quiet", ""},
		{"off without a mode before", "performance", "", onAC, acAllowed, "balanced", ""},
		{"off never back to Turbo", "performance", "performance", onAC, acAllowed, "balanced", ""},
		{"low charge stays", "balanced-performance", "quiet", lowCharge, lowAllowed, "balanced-performance", client.TurboRefusedLowCharge},
		{"battery stays", "low-power", "quiet", onBattery, batteryAllowed, "low-power", client.TurboRefusedOnBattery},
		{"battery, current not allowed", "quiet", "quiet", onBattery, batteryAllowed, "balanced", client.TurboRefusedOnBattery},
	}
	for _, testCase := range cases {
		target, refusal := ToggleTurbo(testCase.current, testCase.back, testCase.power, testCase.allowed)
		if target != testCase.target || refusal != testCase.refusal {
			t.Errorf("%s: got %q %q, want %q %q", testCase.name, target, refusal, testCase.target, testCase.refusal)
		}
	}
}
