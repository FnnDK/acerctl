package devicetest

import (
	"context"
	"os"
	"slices"
	"strings"

	"acerctl/daemon/client"
)

// USB charging only shows with the laptop off, so the owner shuts it down
// after the test and says what they saw the next time.

// PowerOff is that step, kept with the result until it is answered.
type PowerOff struct {
	BootID string `json:"bootID"` // the boot of the test
	Before uint32 `json:"before"` // level USB charging goes back to
	IsDone bool   `json:"isDone"` // the laptop started again since; set by LoadResult
}

// bootID changes at every start of the laptop, not when it wakes up.
func bootID() string {
	id, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(id))
}

// offerPowerOff asks whether the owner will shut the laptop down after the
// test, and leaves USB charging on for it.
func (t *Test) offerPowerOff(ctx context.Context, levels []uint32) outcome {
	kept := unconfirmed("usb_charging_kept")
	if t.isPartial { // no result is kept to answer later
		return kept
	}
	if t.ui.Ask(ctx, Question{Kind: "power_off", Args: []string{}, Answers: []Answer{Yes}}) != Yes {
		return kept
	}
	usb := t.setting("usb_charging")
	before, _ := usb.before.(uint32)
	level := before
	if percent := t.readPower().percent; level == 0 || percent <= level { // it would not charge now
		on := slices.DeleteFunc(slices.Clone(levels), func(level uint32) bool { return level == 0 })
		if len(on) == 0 {
			return kept
		}
		level = slices.Min(on)
	}
	if isKept, err := t.keeps(ctx, usb, level); err != nil {
		return refused(err)
	} else if !isKept {
		return failed("not_kept")
	}
	usb.isHeld = level != before
	t.powerOff = &PowerOff{BootID: bootID(), Before: before}
	return unconfirmed("power_off_pending")
}

// AnswerPowerOff ends the step: USB charging goes back to its level, the
// answer to its check, and the result is saved.
func (r *Result) AnswerPowerOff(daemon Daemon, answer Answer) error {
	if r.PowerOff == nil {
		return nil
	}
	test, err := openTest(daemon)
	if err != nil {
		return err
	}
	// written only when it changed: acerd may ask for the password
	if level, err := test.property(client.IfBattery, "UsbCharging"); err != nil {
		return err
	} else if level != r.PowerOff.Before {
		if err := daemon.Call(client.IfBattery, "SetUsbCharging", nil, r.PowerOff.Before); err != nil {
			return err
		}
	}
	test.checks = r.Checks
	for i := range test.checks {
		switch check := &test.checks[i]; {
		case check.Kind == "usb_charging":
			result := map[Answer]outcome{Yes: passed("owner_saw"), No: failed("owner_did_not_see")}[answer]
			if result.status == "" {
				result = unconfirmed("usb_charging_kept")
			}
			check.Status, check.Detail = result.status, result.detail
		case check.Detail == "restored_usb_on":
			check.Detail = "restored"
		}
	}
	updated, err := test.Result()
	if err != nil {
		return err
	}
	updated.FinishedAt = r.FinishedAt
	*r = updated // without the step, and to be reported again
	return r.Save()
}
