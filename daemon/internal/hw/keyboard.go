package hw

import (
	"regexp"
	"strconv"
)

// Whether the internal keyboard has a numeric keypad is not something the
// firmware reports: no WMI method answers it and no DMI type 170 code
// describes the keyboard layout. Nor does evdev: atkbd advertises every keypad
// key on any keyboard. So this is a per-model table: Acer model names carry
// the screen size (Nitro AN515-58 and ANV15-52: 15"; Predator PHN16-72: 16";
// Swift SF314-57: 14"), 15" and larger laptops have a keypad and smaller ones
// do not, apart from the thin lines in noNumpad.

// modelCode finds the model in a DMI product name ("Nitro ANV15-52",
// "Predator PH315-55", "Predator PT516-52s"): the series letters, then two or
// three digits whose last two are the screen size in inches.
var modelCode = regexp.MustCompile(`\b([A-Z]{1,4})(\d{2,3})[A-Za-z]{0,2}-\d`)

// noNumpad are the 15" and larger series without a keypad, as letters and
// digits of the product name.
var noNumpad = map[string]bool{
	"PT515": true, // Predator Triton 500
	"PTN16": true, // Predator Triton Neo 16
}

// Numpad says whether the laptop named product has a numeric keypad. isKnown
// is false when the name carries no screen size of a laptop (10" to 18").
func Numpad(product string) (hasNumpad, isKnown bool) {
	match := modelCode.FindStringSubmatch(product)
	if match == nil {
		return false, false
	}
	size, _ := strconv.Atoi(match[2][len(match[2])-2:])
	if size < 10 || size > 18 {
		return false, false
	}
	return size >= 15 && !noNumpad[match[1]+match[2]], true
}
