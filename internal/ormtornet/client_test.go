package ormtornet_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"kodbox/internal/ormtornet"
	"kodbox/internal/ormtornet/towertest"
)

func client(t *testing.T, s *towertest.Server, origin string) *ormtornet.Client {
	t.Helper()
	c, err := ormtornet.New(s.URL, origin)
	if err != nil {
		t.Fatal(err)
	}
	c.RetryWait = 20 * time.Millisecond
	return c
}

// until läser händelser tills en av typen T uppfyller villkoret.
func until[T any](t *testing.T, p *ormtornet.Play, ok func(T) bool) T {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case event, open := <-p.Events():
			if !open {
				t.Fatal("händelserna tog slut")
			}
			if v, match := event.(T); match && ok(v) {
				return v
			}
		case <-timeout:
			t.Fatalf("väntade förgäves på %T", *new(T))
		}
	}
}

func inPhase(phase string) func(ormtornet.State) bool {
	return func(s ormtornet.State) bool { return s.Phase == phase }
}

func TestPlayAndReconnect(t *testing.T) {
	srv := towertest.New(t)
	c := client(t, srv, towertest.Origin)
	hall, err := c.Hall(context.Background())
	if err != nil || len(hall.Towers) != 1 {
		t.Fatalf("salen: %+v, %v", hall, err)
	}
	if name := hall.Towers[0].Name; strings.ContainsRune(string(name), '\x1b') {
		t.Fatalf("styrkoden är kvar i namnet: %q", name)
	}

	p := c.Enter(hall.Towers[0], ormtornet.NewWanderer())
	defer p.Close()
	until(t, p, inPhase(ormtornet.PhaseLobby))
	p.Ready()
	until(t, p, inPhase(ormtornet.PhasePlay))
	p.Act(ormtornet.ActNorth)
	if a := until(t, p, func(ormtornet.Answer) bool { return true }); a.Text != "Där är bara mur." {
		t.Fatalf("svaret: %+v", a)
	}
	p.Act(ormtornet.ActEast)
	until(t, p, func(s ormtornet.State) bool { me, _ := s.Me(); return me.X == 1 && s.Fight != nil })

	// Nätet hackar: samma vandrare kommer tillbaka till samma rum, med
	// samma namn och märke.
	srv.Drop()
	until(t, p, func(ormtornet.Lost) bool { return true })
	until(t, p, func(s ormtornet.State) bool { me, _ := s.Me(); return me.X == 1 })
	joins := srv.Joins()
	if len(joins) != 2 || joins[1]["name"] != "Dagny Ekfot" || joins[0]["marke"] != joins[1]["marke"] || joins[0]["sida"] != joins[1]["sida"] {
		t.Fatalf("återkomsten: %+v", joins)
	}

	srv.Close()
	until(t, p, func(e ormtornet.Ended) bool { return e.Reason == ormtornet.ErrClosed.Error() })
	if _, open := <-p.Events(); open {
		t.Fatal("det kom något efter att tornet stängt")
	}
}

func TestRefusals(t *testing.T) {
	srv := towertest.New(t)
	// Tornväktaren känner inte igen Kodbox.
	c := client(t, srv, "ssh://okand")
	if _, err := c.Hall(context.Background()); !errors.Is(err, ormtornet.ErrRefused) {
		t.Fatalf("fel origin: %v", err)
	}
	tower := ormtornet.Tower{Code: towertest.Code, Key: towertest.Key}
	p := c.Enter(tower, ormtornet.NewWanderer())
	until(t, p, func(e ormtornet.Ended) bool { return e.Reason == ormtornet.ErrRefused.Error() })

	// Ett torn som inte finns längre.
	p = client(t, srv, towertest.Origin).Enter(ormtornet.Tower{Code: towertest.Code, Key: "fel"}, ormtornet.NewWanderer())
	until(t, p, func(e ormtornet.Ended) bool { return e.Reason == ormtornet.ErrClosed.Error() })

	// Ett nyare protokoll sägs rakt ut i stället för att visas fel.
	srv.Protocol = 3
	p = client(t, srv, towertest.Origin).Enter(tower, ormtornet.NewWanderer())
	until(t, p, func(e ormtornet.Ended) bool { return e.Reason == ormtornet.ErrProtocol.Error() })

	// Ingen server alls.
	gone, _ := ormtornet.New("http://127.0.0.1:1/ormtornet", towertest.Origin)
	if _, err := gone.Hall(context.Background()); !errors.Is(err, ormtornet.ErrNoAnswer) {
		t.Fatalf("ingen server: %v", err)
	}
	for _, bad := range []string{"", "example.org", "ftp://example.org"} {
		if _, err := ormtornet.New(bad, towertest.Origin); err == nil {
			t.Errorf("adressen %q godkändes", bad)
		}
	}
}

func TestCloseStopsEverything(t *testing.T) {
	srv := towertest.New(t)
	p := client(t, srv, towertest.Origin).Enter(ormtornet.Tower{Code: towertest.Code, Key: towertest.Key}, ormtornet.NewWanderer())
	until(t, p, inPhase(ormtornet.PhaseLobby))
	p.Close()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, open := <-p.Events():
			if !open {
				return
			}
		case <-timeout:
			t.Fatal("händelserna stängdes aldrig")
		}
	}
}

// Tornet frågar ibland om vandraren är kvar. Den som inte har skickat något
// på en stund ska ändå kunna svara, och inte tappa förbindelsen.
func TestPingWhenIdle(t *testing.T) {
	srv := towertest.New(t)
	c := client(t, srv, towertest.Origin)
	c.WriteWait = 30 * time.Millisecond
	hall, err := c.Hall(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p := c.Enter(hall.Towers[0], ormtornet.NewWanderer())
	defer p.Close()
	until(t, p, inPhase(ormtornet.PhaseLobby))
	time.Sleep(3 * c.WriteWait)
	srv.Ping()
	quiet := time.After(300 * time.Millisecond)
	for {
		select {
		case event := <-p.Events():
			if _, lost := event.(ormtornet.Lost); lost {
				t.Fatal("förbindelsen bröts när tornet frågade")
			}
		case <-quiet:
			if n := len(srv.Joins()); n != 1 {
				t.Fatalf("gick in %d gånger", n)
			}
			return
		}
	}
}
