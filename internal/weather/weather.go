// Package weather hämtar väderprognosen för en ort från SMHI:s öppna data.
// Det enda som skickas dit är ortens koordinater.
package weather

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// API är SMHI:s adress för prognoser.
const API = "https://opendata-download-metfcst.smhi.se"

const (
	refreshAfter = 30 * time.Minute // så gammal får en prognos bli innan en ny hämtas
	retryAfter   = 5 * time.Minute  // så länge väntar nästa försök när SMHI inte svarar
	keepFor      = 12 * time.Hour   // så länge visas den senaste prognosen ändå
	maxBody      = 4 << 20
)

// Point är vädret vid en tidpunkt.
type Point struct {
	At     time.Time
	Temp   float64 // grader
	Wind   float64 // m/s
	Gust   float64 // m/s i byarna
	From   float64 // väderstrecket det blåser från, i grader
	Symbol int     // SMHI:s vädersymbol, 1–27
}

// Client håller prognosen för en ort. Den hämtas bara när någon tittar,
// och högst en gång i halvtimmen för alla tillsammans.
type Client struct {
	Place string

	url  string
	http *http.Client
	log  *slog.Logger

	mu      sync.Mutex
	points  []Point
	fetched time.Time
	tried   time.Time
	busy    bool
}

// New gör en klient för orten och börjar hämta prognosen. api är tom för
// SMHI:s vanliga adress.
func New(api, place string, lat, lon float64, log *slog.Logger) *Client {
	if api == "" {
		api = API
	}
	coord := func(v float64) string { return strconv.FormatFloat(math.Round(v*1e4)/1e4, 'f', -1, 64) }
	c := &Client{Place: place, log: log, http: &http.Client{Timeout: 20 * time.Second},
		url: strings.TrimSuffix(api, "/") + "/api/category/snow1g/version/1/geotype/point/lon/" + coord(lon) + "/lat/" + coord(lat) + "/data.json"}
	c.Forecast()
	return c
}

// Forecast ger den senaste prognosen, eller nil när det inte finns någon.
// Den väntar aldrig: är prognosen gammal hämtas en ny i bakgrunden.
func (c *Client) Forecast() []Point {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if !c.busy && now.Sub(c.fetched) > refreshAfter && now.Sub(c.tried) > retryAfter {
		c.busy, c.tried = true, now
		go c.refresh()
	}
	if now.Sub(c.fetched) > keepFor {
		return nil
	}
	return c.points
}

func (c *Client) refresh() {
	points, err := c.fetch()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.busy = false
	if err != nil {
		c.log.Warn("väderprognosen gick inte att hämta", "fel", err)
		return
	}
	c.points, c.fetched = points, time.Now()
}

func (c *Client) fetch() ([]Point, error) {
	resp, err := c.http.Get(c.url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SMHI svarade %s", resp.Status)
	}
	return parse(io.LimitReader(resp.Body, maxBody))
}

func parse(r io.Reader) ([]Point, error) {
	var raw struct {
		Series []struct {
			Time time.Time `json:"time"`
			Data struct {
				Temp   *float64 `json:"air_temperature"`
				Wind   float64  `json:"wind_speed"`
				Gust   float64  `json:"wind_speed_of_gust"`
				From   float64  `json:"wind_from_direction"`
				Symbol float64  `json:"symbol_code"`
			} `json:"data"`
		} `json:"timeSeries"`
	}
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, err
	}
	var points []Point
	for _, s := range raw.Series {
		d := s.Data
		// 9999 betyder att värdet saknas.
		if d.Temp == nil || math.Abs(*d.Temp) > 100 || Word(int(d.Symbol)) == "" {
			continue
		}
		points = append(points, Point{At: s.Time, Temp: *d.Temp, Wind: d.Wind, Gust: d.Gust, From: d.From, Symbol: int(d.Symbol)})
	}
	if len(points) == 0 {
		return nil, fmt.Errorf("prognosen är tom")
	}
	return points, nil
}

// words är symbolerna 1–27 i ord, högst 13 tecken så att de ryms i rutan.
var words = [...]string{"",
	"klart", "nästan klart", "växlande moln", "halvklart", "molnigt", "mulet", "dimma",
	"lätta skurar", "skurar", "rejäla skurar", "åskskurar",
	"snöblandat", "snöblandat", "snöblandat", "lätta snöbyar", "snöbyar", "täta snöbyar",
	"lätt regn", "regn", "kraftigt regn", "åska",
	"snöblandat", "snöblandat", "snöblandat", "lätt snö", "snö", "mycket snö"}

// Word är vädersymbolen i ord, eller tom för en okänd symbol.
func Word(symbol int) string {
	if symbol < 1 || symbol >= len(words) {
		return ""
	}
	return words[symbol]
}

// WindFrom är väderstrecket det blåser från.
func (p Point) WindFrom() string {
	names := [...]string{"nord", "nordost", "ost", "sydost", "syd", "sydväst", "väst", "nordväst"}
	return names[((int(math.Round(p.From/45))%8)+8)%8]
}

// Now är vädret som gäller närmast now. Svaret är falskt om prognosen inte
// räcker dit.
func Now(points []Point, now time.Time) (Point, bool) {
	var best Point
	near := 4 * time.Hour
	for _, p := range points {
		if d := p.At.Sub(now).Abs(); d < near {
			best, near = p, d
		}
	}
	return best, !best.At.IsZero()
}

// Day är en dag i sammandrag.
type Day struct {
	Date     time.Time
	Min, Max float64
	Word     string // vädret på dagen, mellan 8 och 20
}

// Days är de n närmaste dagarna i now:s tidszon. Fram till klockan 15 är
// dagen i dag, med det som är kvar av den, den första.
func Days(points []Point, now time.Time, n int) []Day {
	var days []Day
	date := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	if now.Hour() >= 15 {
		date = date.AddDate(0, 0, 1)
	}
	for ; len(days) < n; date = date.AddDate(0, 0, 1) {
		day := Day{Date: date, Min: math.Inf(1), Max: math.Inf(-1)}
		var symbols []int
		for _, p := range points {
			at := p.At.In(now.Location())
			if at.Year() != date.Year() || at.YearDay() != date.YearDay() || at.Before(now.Add(-time.Hour)) {
				continue
			}
			day.Min, day.Max = min(day.Min, p.Temp), max(day.Max, p.Temp)
			if at.Hour() >= 8 && at.Hour() <= 20 {
				symbols = append(symbols, p.Symbol)
			}
		}
		if len(symbols) == 0 {
			break // prognosen räcker inte längre
		}
		day.Word = summary(symbols)
		days = append(days, day)
	}
	return days
}

// summary är dagens väder i ett ord: det vanligaste. Faller det regn eller
// snö minst en fjärdedel av tiden är det nederbörden som nämns.
func summary(symbols []int) string {
	const firstWet = 8
	wet := 0
	for _, s := range symbols {
		if s >= firstWet {
			wet++
		}
	}
	rainy := wet*4 >= len(symbols)
	count := map[string]int{}
	best, most := 0, 0
	for _, s := range symbols {
		if (s >= firstWet) == rainy {
			count[Word(s)]++
		}
	}
	for _, s := range symbols {
		// Är två lika vanliga gäller det sämre vädret.
		if n := count[Word(s)]; n > most || n == most && s > best {
			best, most = s, n
		}
	}
	return Word(best)
}
