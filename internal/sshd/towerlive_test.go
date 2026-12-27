package sshd

import (
	"os"
	"strings"
	"testing"
	"time"

	"kodbox/internal/config"
)

// TestTowerLive vandrar i en riktig tornväktare, för att se att Kodbox och
// Ormtornet fortfarande talar samma språk. Den körs bara när adressen är
// satt. I Ormtornets mapp:
//
//	go run . -vaktare -addr 127.0.0.1:8790 -origins ssh://kodbox -torn-flaggor "-min 1 -turtid 4s -sol 8"
//
// och här:
//
//	KODBOX_TOWER=http://127.0.0.1:8790/ormtornet go test -v -run TowerLive ./internal/sshd
func TestTowerLive(t *testing.T) {
	url := os.Getenv("KODBOX_TOWER")
	if url == "" {
		t.Skip("KODBOX_TOWER är inte satt")
	}
	b := startBBSWith(t, false, func(cfg *config.Config) { cfg.Ormtornet.Server = url })
	_, boKey := b.member("Bo")
	_, ciaKey := b.member("Cia")
	wide, slim := b.dial("x", boKey, 80, 24), b.dial("x", ciaKey, 38, 20)
	show := func(what string) { t.Logf("%s\n%s\n%s", what, wide.text(), slim.text()) }

	wide.expect("[O] Ormtornet")
	wide.press("o")
	wide.expect("N nytt torn")
	wide.press("n")
	wide.expect("Vid tornets fot")
	wide.expect("Önska en klass")
	slim.expect("[O] Ormtornet")
	slim.press("o")
	slim.expect("vandrare")
	slim.press("\r")
	slim.expect("(du)")
	show("lobbyn")
	wide.press("b")
	wide.expect("Målet")
	show("boken")
	wide.press("\x1b")
	wide.expect("Vid tornets fot")
	wide.press(" \r")
	slim.press("\r")
	for _, tm := range []*term{wide, slim} {
		tm.expect("Enter lägg undan kortet")
	}
	show("inträdet")
	wide.press("\r")
	slim.press("\r")

	// Pröva väggarna runt, ta det som finns och slåss när det går.
	moves := []string{"\x1b[C", "\x1b[B", "\x1b[D", "\x1b[A", "s"}
	over := func(tm *term) bool { return strings.Contains(tm.text(), "[Placeringen]") }
	for i := 0; !over(wide) || !over(slim); i++ {
		if i > 400 {
			show("fastnade")
			t.Fatal("vandringen tog aldrig slut")
		}
		for n, tm := range []*term{wide, slim} {
			switch screen := tm.text(); {
			case over(tm):
			case strings.Contains(screen, "Strid:"):
				tm.press("a")
			case strings.Contains(screen, "Enter lägg"):
				tm.press("\r")
			default:
				tm.press(moves[(i/3+i+n*2)%len(moves)])
			}
		}
		time.Sleep(150 * time.Millisecond)
		if i%12 == 5 {
			show("vandringen")
		}
	}
	show("slutet")
	for range 5 {
		wide.press("\x1b[C")
		slim.press("\x1b[C")
		time.Sleep(3 * time.Second) // reprisen hinner några rundor
		show("nästa flik")
	}
	wide.press("\r\r")
	slim.press("\r\r")
	wide.expect("Vid tornets fot")
	wide.expect("Förra vandringen")
}
