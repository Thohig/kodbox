package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTimezone(t *testing.T) {
	// Svensk tid som standard, med sommartid, även om servern går på UTC.
	loc := Default().Location()
	winter := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC).In(loc).Format("15:04")
	summer := time.Date(2026, 6, 27, 12, 0, 0, 0, time.UTC).In(loc).Format("15:04")
	if winter != "13:00" || summer != "14:00" {
		t.Fatalf("12:00 UTC blev %s på vintern och %s på sommaren", winter, summer)
	}

	path := filepath.Join(t.TempDir(), "kodbox.toml")
	os.WriteFile(path, []byte(`timezone = "America/New_York"`), 0o600)
	cfg, err := Load(path)
	if err != nil || cfg.Location().String() != "America/New_York" {
		t.Fatalf("Load: %v, %v", cfg.Location(), err)
	}
	os.WriteFile(path, []byte(`timezone = "Sverige"`), 0o600)
	if _, err := Load(path); err == nil {
		t.Fatal("en okänd tidszon ska ge fel")
	}
}
