// Package limits har två enkla spärrar: Rate (högst N händelser per
// tidsfönster) och Slots (högst N samtidiga). Båda räknar per nyckel,
// till exempel en IP-adress eller ett konto.
package limits

import (
	"sync"
	"time"
)

// Rate tillåter högst max händelser per nyckel inom ett glidande fönster.
type Rate struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
	calls  int
	Now    func() time.Time // kan bytas i tester
}

func NewRate(max int, window time.Duration) *Rate {
	return &Rate{max: max, window: window, hits: map[string][]time.Time{}, Now: time.Now}
}

// Allow räknar en händelse och säger om den ryms inom gränsen.
// En nekad händelse räknas inte.
func (r *Rate) Allow(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.Now()
	r.calls++
	if r.calls%1000 == 0 {
		r.sweep(now)
	}
	recent := r.prune(r.hits[key], now)
	if len(recent) >= r.max {
		r.hits[key] = recent
		return false
	}
	r.hits[key] = append(recent, now)
	return true
}

func (r *Rate) prune(times []time.Time, now time.Time) []time.Time {
	cutoff := now.Add(-r.window)
	i := 0
	for i < len(times) && !times[i].After(cutoff) {
		i++
	}
	return times[i:]
}

// sweep tar bort nycklar som inte har några färska händelser, så att
// kartan inte växer i all evighet.
func (r *Rate) sweep(now time.Time) {
	for key, times := range r.hits {
		if len(r.prune(times, now)) == 0 {
			delete(r.hits, key)
		}
	}
}

// Slots tillåter högst max samtidiga per nyckel.
type Slots struct {
	mu   sync.Mutex
	max  int
	used map[string]int
}

func NewSlots(max int) *Slots {
	return &Slots{max: max, used: map[string]int{}}
}

// Acquire tar en plats om det finns någon ledig. Varje lyckat anrop
// ska följas av ett Release.
func (s *Slots) Acquire(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used[key] >= s.max {
		return false
	}
	s.used[key]++
	return true
}

func (s *Slots) Release(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used[key] <= 1 {
		delete(s.used, key)
		return
	}
	s.used[key]--
}
