package weather

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

var stockholm = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		panic(err)
	}
	return loc
}()

func TestDays(t *testing.T) {
	at := func(day, hour int, temp float64, symbol int) Point {
		return Point{At: time.Date(2026, 12, day, hour, 0, 0, 0, stockholm).UTC(), Temp: temp, Symbol: symbol}
	}
	points := []Point{
		at(27, 9, 1, 1), at(27, 12, 3, 6), at(27, 18, 2, 6),
		// Mest mulet, men regn en fjärdedel av dagen. Natten räknas i
		// temperaturen men inte i vädret.
		at(28, 2, -4, 26), at(28, 8, 0, 6), at(28, 11, 5, 6), at(28, 14, 5, 19), at(28, 17, 4, 6),
		at(29, 0, 9, 1), at(29, 13, 7, 4), at(29, 19, 6, 4),
	}
	now := time.Date(2026, 12, 27, 11, 0, 0, 0, stockholm)
	days := Days(points, now, 3)
	if len(days) != 3 || days[0].Date.Day() != 27 || days[0].Word != "mulet" || days[0].Min != 2 || days[0].Max != 3 {
		t.Fatalf("på förmiddagen: %+v", days)
	}
	if d := days[1]; d.Word != "regn" || d.Min != -4 || d.Max != 5 {
		t.Fatalf("måndag: %+v", d)
	}
	days = Days(points, now.Add(6*time.Hour), 3)
	if len(days) != 2 || days[0].Date.Day() != 28 || days[1].Word != "halvklart" {
		t.Fatalf("på kvällen: %+v", days)
	}
	if p, ok := Now(points, now); !ok || p.Temp != 3 {
		t.Fatalf("nu: %+v", p)
	}
	if _, ok := Now(points, now.AddDate(0, 0, 9)); ok {
		t.Fatal("prognosen räcker inte nio dagar")
	}
}

func TestWords(t *testing.T) {
	for _, w := range words {
		if utf8.RuneCountInString(w) > 13 {
			t.Errorf("%q ryms inte i rutan", w)
		}
	}
	for from, want := range map[float64]string{0: "nord", 212: "sydväst", 359: "nord", 90: "ost"} {
		if got := (Point{From: from}).WindFrom(); got != want {
			t.Errorf("%v grader: %s", from, got)
		}
	}
}

func TestFetchIsShared(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if !strings.HasSuffix(r.URL.Path, "/lon/11.97/lat/57.71/data.json") {
			t.Errorf("adressen: %s", r.URL.Path)
		}
		io.WriteString(w, `{"timeSeries":[{"time":"2026-12-27T20:00:00Z","data":{"air_temperature":5.4,"wind_speed":7.3,"symbol_code":6}},
			{"time":"2026-12-27T21:00:00Z","data":{"air_temperature":9999,"symbol_code":6}},{"time":"2026-12-27T22:00:00Z","data":{"symbol_code":6}}]}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "Göteborg", 57.71, 11.97, slog.New(slog.DiscardHandler))
	for i := 0; len(c.Forecast()) == 0; i++ {
		if i > 500 {
			t.Fatal("prognosen kom aldrig")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for range 20 {
		c.Forecast()
	}
	if p := c.Forecast(); len(p) != 1 || p[0].Temp != 5.4 || asked.Load() != 1 {
		t.Fatalf("%+v efter %d frågor", p, asked.Load())
	}
}

func TestBrokenAnswers(t *testing.T) {
	for _, body := range []string{"", "<html>", `{}`, `{"timeSeries":[]}`} {
		if _, err := parse(strings.NewReader(body)); err == nil {
			t.Errorf("%q godkändes", body)
		}
	}
}
