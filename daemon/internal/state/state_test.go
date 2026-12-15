package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMovesLegacyNitroKey(t *testing.T) {
	for _, tc := range []struct{ file, want string }{
		{`{"nitro_key":"app"}`, "app"},
		{`{"nitro_key":"app","sense_key":"cycle"}`, "cycle"},
		{`{"sense_key":"app"}`, "app"},
	} {
		path := filepath.Join(t.TempDir(), "state.json")
		if err := os.WriteFile(path, []byte(tc.file), 0o644); err != nil {
			t.Fatal(err)
		}
		data := Load(path).Data
		if data.SenseKey != tc.want || data.LegacyNitroKey != "" {
			t.Errorf("%s: SenseKey=%q LegacyNitroKey=%q, want %q and empty", tc.file, data.SenseKey, data.LegacyNitroKey, tc.want)
		}
	}
}
