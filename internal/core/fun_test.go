package core

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDiceCoinAndEmote(t *testing.T) {
	f := newFixture(t)
	bo, _ := f.member("Bo")
	channels, err := f.Channels(bo.ID)
	if err != nil || len(channels) == 0 {
		t.Fatal(channels, err)
	}
	ch := channels[0].ID
	next := []int{2, 4}
	f.random = func(n int) int { v := next[0]; next = append(next[1:], v); return v % n }

	for form, want := range map[string]string{
		"2t6":     "slår 2t6: 3 + 5 = 8",
		"2T6 + 3": "slår 2t6+3: 3 + 5 + 3 = 11",
		"2d6-10":  "slår 2t6-10: 3 + 5 - 10 = -2",
	} {
		next = []int{2, 4}
		m, err := f.RollDice(bo.ID, ch, form)
		if err != nil || m.Body != want || m.Kind != KindDice {
			t.Errorf("%s: %+v %v", form, m, err)
		}
	}
	next = []int{2}
	if m, err := f.RollDice(bo.ID, ch, ""); err != nil || m.Body != "slår t6: 3" {
		t.Errorf("%+v %v", m, err)
	}
	for _, form := range []string{"hej", "0t6", "21t6", "t1", "t1001", "2t6+", "999999t6"} {
		if _, err := f.RollDice(bo.ID, ch, form); !errors.Is(err, ErrDice) {
			t.Errorf("%s: %v", form, err)
		}
	}
	next = []int{1}
	if m, _ := f.FlipCoin(bo.ID, ch); m.Body != "singlar slant: klave" || m.Kind != KindCoin {
		t.Errorf("%+v", m)
	}
	if m, err := f.Emote(bo.ID, ch, "dansar\x1b[2J"); err != nil || strings.Contains(m.Body, "\x1b") || m.Kind != KindEmote {
		t.Errorf("%+v %v", m, err)
	}
	if _, err := f.Emote(bo.ID, ch, " "); !errors.Is(err, ErrEmote) {
		t.Error(err)
	}
	history, _ := f.History(bo.ID, ch, 0, 1)
	if history[0].Kind != KindEmote {
		t.Errorf("slaget sparades inte: %+v", history)
	}
}

func TestParsePoll(t *testing.T) {
	for text, want := range map[string]string{
		"Fika?":                         "Fika?|ja|nej",
		"Pizza eller sushi?":            "Pizza eller sushi?|Pizza|sushi",
		"Röd, grön eller blå?":          "Röd, grön eller blå?|Röd|grön|blå",
		"Vad äter vi? pizza, sushi , ,": "Vad äter vi?|pizza|sushi",
	} {
		q, options, err := parsePoll(text)
		if got := strings.Join(slices.Insert(options, 0, q), "|"); err != nil || got != want {
			t.Errorf("%s: %s %v", text, got, err)
		}
	}
	for _, text := range []string{"", "?", "Fika", "Ska vi äta pizza eller sushi?", "A? b", "A? b, B", "A? 1,2,3,4,5,6,7,8,9", "A? b, " + strings.Repeat("x", 31)} {
		if q, options, err := parsePoll(text); err == nil {
			t.Errorf("%q gick bra: %s %v", text, q, options)
		}
	}
}

func TestPoll(t *testing.T) {
	f := newFixture(t)
	bo, _ := f.member("Bo")
	cia, _ := f.member("Cia")
	channels, _ := f.Channels(bo.ID)
	ch := channels[0].ID
	want := func(err, target error) {
		t.Helper()
		if !errors.Is(err, target) {
			t.Fatalf("fel = %v, ville ha %v", err, target)
		}
	}
	want(f.Vote(bo.ID, ch, "1"), ErrPollClosed)
	m, err := f.StartPoll(bo.ID, ch, "Mat? pizza, sushi")
	want(err, nil)
	before, _ := f.History(bo.ID, ch, 0, 50)
	_, err = f.StartPoll(cia.ID, ch, "Fika?")
	want(err, ErrPollOpen)
	if after, _ := f.History(bo.ID, ch, 0, 50); len(after) != len(before) {
		t.Fatal("den nekade frågan står i chatten")
	}
	want(f.Vote(bo.ID, ch, "3"), ErrPollVote)
	want(f.Vote(bo.ID, ch, ""), ErrPollVote)
	want(f.Vote(bo.ID, ch, "1"), nil)
	want(f.Vote(cia.ID, ch, "SUSHI"), nil)
	want(f.Vote(bo.ID, ch, "2"), nil) // ändrar sig
	last := f.rec.edited[len(f.rec.edited)-1]
	if last.ID != m.ID || !strings.Contains(last.Detail, "1. pizza  ·········· 0\n2. sushi  ██████████ 2\n2 röster") {
		t.Fatalf("raden = %+v", last)
	}
	if err := f.ClosePoll(cia.ID, ch); err == nil {
		t.Fatal("Cia avslutade Bos omröstning")
	}
	want(f.ClosePoll(bo.ID, ch), nil)
	want(f.Vote(bo.ID, ch, "1"), ErrPollClosed)

	// En ny går att starta, sysop får avsluta, och efter ett dygn är den slut.
	_, err = f.StartPoll(bo.ID, ch, "Fika?")
	want(err, nil)
	want(f.ClosePoll(f.sysop.ID, ch), nil)
	_, err = f.StartPoll(bo.ID, ch, "Fika igen?")
	want(err, nil)
	f.clock = f.clock.Add(pollAge + time.Minute)
	want(f.Vote(bo.ID, ch, "ja"), ErrPollClosed)
	m, err = f.StartPoll(cia.ID, ch, "Ny?")
	want(err, nil)
	want(f.DeleteMessage(f.sysop.ID, m.ID), nil)
	want(f.Vote(bo.ID, ch, "ja"), ErrPollClosed)
}

// TestQuietChannels: ett projekts kanal är tyst efter ett dygn utan rader.
func TestQuietChannels(t *testing.T) {
	f := newFixture(t)
	bo, _ := f.member("Bo")
	p, err := f.CreateProject(bo.ID, "robot", "")
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string, want bool) int64 {
		t.Helper()
		channels, err := f.Channels(bo.ID)
		if err != nil {
			t.Fatal(err)
		}
		var id int64
		for _, ch := range channels {
			if ch.ProjectID == 0 && ch.Quiet {
				t.Fatalf("%s: en vanlig kanal är tyst", when)
			}
			if ch.ProjectID == p.ID {
				id = ch.ID
				if ch.Quiet != want {
					t.Fatalf("%s: tyst = %v", when, ch.Quiet)
				}
			}
		}
		return id
	}
	id := check("ny", false)
	f.clock = f.clock.Add(23 * time.Hour)
	check("efter 23 timmar", false)
	f.clock = f.clock.Add(2 * time.Hour)
	check("efter 25 timmar", true)
	if _, err := f.Post(bo.ID, id, "hej"); err != nil {
		t.Fatal(err)
	}
	check("efter en ny rad", false)
}

func TestPythonInChat(t *testing.T) {
	f := newFixture(t)
	bo, _ := f.member("Bo")
	channels, _ := f.Channels(bo.ID)
	ch := channels[0].ID
	f.opts.Containers = true
	if _, err := f.StartPython(bo.ID, ch, "1+1"); !errors.Is(err, ErrFeatureOff) {
		t.Fatalf("utan funktionen: %v", err)
	}
	f.SetFeature(f.sysop.ID, bo.ID, FeatureRun, true)
	if _, err := f.StartPython(bo.ID, ch, "  "); !errors.Is(err, ErrPython) {
		t.Fatal(err)
	}
	if _, err := f.StartPython(bo.ID, 999, "1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("okänd kanal: %v", err)
	}
	code, err := f.StartPython(bo.ID, ch, " 1+1\x1b[2J ")
	if err != nil || strings.Contains(code, "\x1b") {
		t.Fatalf("%q %v", code, err)
	}
	m, err := f.FinishPython(bo.ID, ch, "1+1", "2\x1b[31m", false, 10*time.Second)
	if err != nil || m.Kind != KindPython || m.Body != "1+1" || strings.Contains(m.Detail, "\x1b") {
		t.Fatalf("%+v %v", m, err)
	}
	if m, _ := f.FinishPython(bo.ID, ch, "x=1", "", false, 10*time.Second); !strings.Contains(m.Detail, "inget svar") {
		t.Fatalf("%+v", m)
	}
	if m, _ := f.FinishPython(bo.ID, ch, "x", "", true, 10*time.Second); m.Detail != "Avbruten efter 10 sekunder" {
		t.Fatalf("%+v", m)
	}
	f.SetFeature(f.sysop.ID, bo.ID, FeatureRun, false)
	if _, err := f.FinishPython(bo.ID, ch, "1", "1", false, 10*time.Second); !errors.Is(err, ErrFeatureOff) {
		t.Fatalf("rätten försvann under tiden: %v", err)
	}
	f.opts.Containers = false
	f.SetFeature(f.sysop.ID, bo.ID, FeatureRun, true)
	if _, err := f.StartPython(bo.ID, ch, "1"); !errors.Is(err, ErrRunOff) {
		t.Fatalf("avstängt på servern: %v", err)
	}
}

func TestFinishFilm(t *testing.T) {
	f := newFixture(t)
	bo, _ := f.member("Bo")
	channels, _ := f.Channels(bo.ID)
	ch := channels[0].ID
	f.opts.Containers = true
	if _, err := f.FinishFilm(bo.ID, ch, "x", []string{"a"}, ""); !errors.Is(err, ErrFeatureOff) {
		t.Fatalf("utan funktionen: %v", err)
	}
	f.SetFeature(f.sysop.ID, bo.ID, FeatureRun, true)
	m, err := f.FinishFilm(bo.ID, ch, "x", []string{"a\x1b[2J", "b\nc", strings.Repeat("d\n", 50)}, "fel")
	if err != nil || m.Kind != KindFilm || len(m.Frames) != 4 || strings.TrimSpace(m.Detail) != "fel" {
		t.Fatalf("%+v %v", m, err)
	}
	for _, frame := range m.Frames {
		if strings.Contains(frame, "\x1b") || strings.Count(frame, "\n") != filmRows-1 {
			t.Errorf("bild: %q", frame)
		}
	}
	if m, _ := f.FinishFilm(bo.ID, ch, "x", make([]string, 500), ""); len(m.Frames) != filmFrames {
		t.Errorf("%d bilder", len(m.Frames))
	}
	if m, _ := f.FinishFilm(bo.ID, ch, "x", nil, ""); !strings.Contains(m.Detail, "inga bilder") {
		t.Errorf("%+v", m)
	}
}

func TestTowerLine(t *testing.T) {
	f := newFixture(t)
	bo, _ := f.member("Bo")
	channels, _ := f.Channels(bo.ID)
	ch := channels[0].ID
	if _, err := f.TowerLine(bo.ID, ch, "startade", ""); err == nil {
		t.Fatal("utan Ormtornet på servern")
	}
	f.opts.Tower = true
	m, err := f.TowerLine(bo.ID, ch, "ledde kanalen", "★ Ylva\x1b[2J")
	if err != nil || m.Kind != KindTower || !strings.HasPrefix(m.Detail, "★ Ylva") || strings.Contains(m.Detail, "\x1b") {
		t.Fatalf("%+v %v", m, err)
	}
	if err := f.TowerChannel(bo.ID, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("okänd kanal: %v", err)
	}
	f.SetFeature(f.sysop.ID, bo.ID, FeatureTower, false)
	if err := f.TowerChannel(bo.ID, ch); !errors.Is(err, ErrFeatureOff) {
		t.Fatalf("avstängt för kontot: %v", err)
	}
}
