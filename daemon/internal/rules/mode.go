// Package rules holds the pure policy of the daemon: which thermal profiles
// are allowed on which power source, how the Sense and Turbo keys move
// between them, and how the five Acer modes map onto the three
// power-profiles-daemon profiles.
// See docs/api-dbus.md §4 and §11.
package rules

import "acerctl/daemon/internal/hw"

// TurboMinPercent is the battery charge required for performance (Turbo)
// on AC and, as an extra, balanced-performance on battery.
const TurboMinPercent = 40

// Allowed returns the profiles permitted now, in the order of supported, and
// the subset that only exists because of a rule beyond the original app
// (flagged to the GUI through Mode.Extras).
func Allowed(supported []string, power hw.Power) (allowed, extras []string) {
	for _, profile := range supported {
		switch {
		case power.Source == "ac":
			switch profile {
			case "quiet", "balanced", "balanced-performance":
				allowed = append(allowed, profile)
			case "performance":
				if power.Percent >= TurboMinPercent {
					allowed = append(allowed, profile)
				}
			}
		default: // battery
			switch profile {
			case "balanced", "low-power":
				allowed = append(allowed, profile)
			case "balanced-performance":
				if power.Percent >= TurboMinPercent {
					allowed = append(allowed, profile)
					extras = append(extras, profile)
				}
			}
		}
	}
	return allowed, extras
}

// Contains reports whether list has item.
func Contains(list []string, item string) bool {
	for _, candidate := range list {
		if candidate == item {
			return true
		}
	}
	return false
}

// Next returns the profile after current in allowed (wrapping), or the first
// allowed profile when current is not allowed. Empty when nothing is allowed.
func Next(allowed []string, current string) string {
	if len(allowed) == 0 {
		return ""
	}
	for i, candidate := range allowed {
		if candidate == current {
			return allowed[(i+1)%len(allowed)]
		}
	}
	return allowed[0]
}

// Why the Turbo key could not turn Turbo on (System.TurboKeyPressed).
const (
	RefusedOnBattery = "battery" // Turbo needs AC
	RefusedLowCharge = "charge"  // Turbo needs TurboMinPercent of charge
)

// ToggleTurbo is the Turbo key's "turbo" action from the current profile:
// Turbo (performance) off, back to the mode before it (back, when still
// allowed), or on when allowed. When Turbo cannot go on now the profile
// stays (moved into allowed if needed) and refusal says why.
func ToggleTurbo(current, back string, power hw.Power, allowed []string) (target, refusal string) {
	if back == "performance" {
		back = ""
	}
	if current == "performance" {
		return Fallback(allowed, back), ""
	}
	if Contains(allowed, "performance") {
		return "performance", ""
	}
	refusal = RefusedLowCharge
	if power.Source != "ac" {
		refusal = RefusedOnBattery
	}
	if Contains(allowed, current) {
		return current, refusal
	}
	return Fallback(allowed, back), refusal
}

// Fallback is the profile to apply when the current one became forbidden:
// the remembered profile for the source if still allowed, else balanced,
// else the first allowed one.
func Fallback(allowed []string, remembered string) string {
	if Contains(allowed, remembered) {
		return remembered
	}
	if Contains(allowed, "balanced") {
		return "balanced"
	}
	if len(allowed) > 0 {
		return allowed[0]
	}
	return ""
}

// PPD profile names (net.hadess.PowerProfiles).
const (
	PPDPowerSaver  = "power-saver"
	PPDBalanced    = "balanced"
	PPDPerformance = "performance"
)

// NearestPPD maps an Acer mode onto the closest PPD profile (many to one).
func NearestPPD(mode string) string {
	switch mode {
	case "low-power", "quiet":
		return PPDPowerSaver
	case "balanced-performance", "performance":
		return PPDPerformance
	default:
		return PPDBalanced
	}
}

// FromPPD picks the best Acer mode for a PPD profile chosen elsewhere (GNOME
// menu), given the power source and what is allowed now.
func FromPPD(ppd string, power hw.Power, allowed []string) string {
	var prefs []string
	switch ppd {
	case PPDPowerSaver:
		if power.Source == "ac" {
			prefs = []string{"quiet", "balanced"}
		} else {
			prefs = []string{"low-power", "balanced"}
		}
	case PPDPerformance:
		prefs = []string{"performance", "balanced-performance", "balanced"}
	default:
		prefs = []string{"balanced"}
	}
	for _, mode := range prefs {
		if Contains(allowed, mode) {
			return mode
		}
	}
	return Fallback(allowed, "")
}

// FromExternal resolves a profile written to platform_profile by a third
// party (not through the PPD) into what the daemon keeps.
func FromExternal(written string, power hw.Power, allowed []string) string {
	if Contains(allowed, written) {
		return written
	}
	return FromPPD(NearestPPD(written), power, allowed)
}
