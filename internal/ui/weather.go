package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"kodbox/internal/weather"
)

var weekdays = [...]string{"Sön", "Mån", "Tis", "Ons", "Tor", "Fre", "Lör"}

// degrees skriver en temperatur i hela grader, aldrig "-0".
func degrees(v float64) string { return fmt.Sprint(int(math.Round(v))) }

func windText(p weather.Point) string {
	text := fmt.Sprintf("%s %s m/s", p.WindFrom(), degrees(p.Wind))
	if math.Round(p.Gust) > math.Round(p.Wind) {
		text += " (" + degrees(p.Gust) + " i byarna)"
	}
	return text
}

// dayText ger dagens namn och temperatur, som "Mån" och "3–6°".
func dayText(d weather.Day, now time.Time) (name, temp string) {
	name = weekdays[d.Date.Weekday()]
	if d.Date.YearDay() == now.YearDay() {
		name = "I dag"
	}
	low, high := degrees(d.Min), degrees(d.Max)
	if low == high {
		return name, low + "°"
	}
	if strings.HasPrefix(low, "-") {
		return name, low + "/" + high + "°" // "-12–-10" är svårläst
	}
	return name, low + "–" + high + "°"
}

// weatherBox är väderrutan på huvudmenyn: vädret nu och de närmaste tre
// dagarna bredvid varandra. Tom när det inte finns någon prognos.
func weatherBox(e *env, width int) string {
	if width < 60 || e.deps.Weather == nil {
		return ""
	}
	now := time.Now()
	points := e.deps.Weather.Forecast()
	at, ok := weather.Now(points, now)
	if !ok {
		return ""
	}
	column := lipgloss.NewStyle().Width((width - 4) / 4)
	top := column.Render(styleDim.Render("Nu ") + styleBold.Render(degrees(at.Temp)+"°"))
	bottom := column.Render(weather.Word(at.Symbol))
	for _, d := range weather.Days(points, now, 3) {
		name, temp := dayText(d, now)
		top += column.Render(styleDim.Render(name+" ") + styleBold.Render(temp))
		bottom += column.Render(d.Word)
	}
	return box(e.deps.Weather.Place+" · "+windText(at), []string{top, bottom}, width)
}

// weatherLines är vädret på Info, där det finns också i en smal terminal.
func weatherLines(e *env) []string {
	if e.deps.Weather == nil {
		return nil
	}
	now := time.Now()
	points := e.deps.Weather.Forecast()
	lines := []string{styleTitle.Render("Vädret i " + e.deps.Weather.Place)}
	at, ok := weather.Now(points, now)
	if !ok {
		return append(lines, styleDim.Render("  Ingen prognos just nu."), "")
	}
	row := func(name, text string) {
		lines = append(lines, "  "+styleDim.Render(name+strings.Repeat(" ", max(6-lipgloss.Width(name), 1)))+text)
	}
	row("Nu", degrees(at.Temp)+"° "+weather.Word(at.Symbol))
	row("Vind", windText(at))
	for _, d := range weather.Days(points, now, 5) {
		name, temp := dayText(d, now)
		row(name, temp+" "+d.Word)
	}
	return append(lines, styleDim.Render("  Källa: SMHI, öppna data"), "")
}
