package hw

import "testing"

func TestNumpad(t *testing.T) {
	for _, testCase := range []struct {
		product            string
		hasNumpad, isKnown bool
	}{
		{"Nitro ANV15-52", true, true},
		{"Nitro AN515-58", true, true},
		{"Aspire AG15-71P", true, true},
		{"Aspire AV15-51", true, true},
		{"Predator PHN16-72 (simulated)", true, true},
		{"Predator PH16-71", true, true},
		{"Predator PH315-55", true, true},
		{"Nitro AN17-41", true, true},
		{"Predator PH18-72", true, true},
		{"Predator PHN14-51", false, true},
		{"Nitro ANV14-61", false, true},
		{"Swift SF314-57", false, true},
		{"Swift Go SFG14-71", false, true},
		{"Predator PT314-51s", false, true},
		{"Predator PT515-51", false, true},
		{"Predator PTN16-51", false, true},
		{"Nitro N50-640", false, false}, // a desktop
		{"Aspire E5-575G", false, false},
		{"To Be Filled By O.E.M.", false, false},
		{"", false, false},
	} {
		hasNumpad, isKnown := Numpad(testCase.product)
		if hasNumpad != testCase.hasNumpad || isKnown != testCase.isKnown {
			t.Errorf("Numpad(%q) = %v, %v; want %v, %v", testCase.product, hasNumpad, isKnown, testCase.hasNumpad, testCase.isKnown)
		}
	}
}
