package sshd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"kodbox/internal/config"
)

// smhi svarar som SMHI, med regn och kyla så att raderna blir långa.
func smhi(t *testing.T, status int) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != 200 {
			w.WriteHeader(status)
			return
		}
		series := []any{}
		start := time.Now().UTC().Truncate(time.Hour)
		for i := range 24 * 7 {
			temp := -12.4
			if i%2 == 1 {
				temp = -10.2
			}
			series = append(series, map[string]any{"time": start.Add(time.Duration(i) * time.Hour), "data": map[string]any{
				"air_temperature": temp, "wind_speed": 17.2, "wind_speed_of_gust": 28.4, "wind_from_direction": 225, "symbol_code": 10}})
		}
		json.NewEncoder(w).Encode(map[string]any{"timeSeries": series})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func weatherOn(api string) func(*config.Config) {
	return func(cfg *config.Config) { cfg.Weather.Enabled, cfg.Weather.API = true, api }
}

// Väderrutan står under de andra rutorna, och ingen av dem försvinner.
func TestWeatherOnMenu(t *testing.T) {
	b := startBBSWith(t, os.Getenv("KODBOX_TEST_SPLIT") != "", weatherOn(smhi(t, 200)))
	_, key := b.member("Bo")
	time.Sleep(200 * time.Millisecond) // prognosen hämtas i bakgrunden
	tm := b.dial("x", key, 80, 24)
	for _, want := range []string{"Göteborg · sydväst 17 m/s (28 i byarna)", "-12/-10°", "rejäla skurar", "Servern", "Nytt i Kodbox", "Sedan sist i chatten", "Lägg på"} {
		tm.expect(want)
	}
	tm.never("…")
	tm.show("Huvudmenyn med väder")

	// I en låg terminal går chatten och de andra rutorna före.
	low := b.dial("x", key, 80, 17)
	low.expect("Nytt i Kodbox")
	low.expect("Lägg på")
	low.never("Göteborg")

	narrow := b.dial("x", key, 38, 20)
	narrow.expect("[I] Info")
	narrow.press("i")
	narrow.expect("Vädret i Göteborg")
	narrow.expect("Källa: SMHI")
	narrow.show("Info, smalt")
}

// Svarar inte SMHI ser huvudmenyn ut som utan väder.
func TestWeatherMissing(t *testing.T) {
	b := startBBSWith(t, false, weatherOn(smhi(t, 503)))
	_, key := b.member("Bo")
	tm := b.dial("x", key, 80, 24)
	tm.expect("Nytt i Kodbox")
	tm.never("Göteborg")
	tm.press("i")
	tm.expect("Ingen prognos just nu.")
}
