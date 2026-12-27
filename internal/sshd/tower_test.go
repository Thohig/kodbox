package sshd

import (
	"os"
	"strings"
	"testing"

	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/ormtornet/towertest"
)

func towerOn(tower *towertest.Server) func(*config.Config) {
	return func(cfg *config.Config) {
		cfg.Ormtornet.Server, cfg.Ormtornet.Origin = tower.URL, towertest.Origin
	}
}

func TestTowerOffByDefault(t *testing.T) {
	b := startBBS(t, nil)
	_, key := b.member("Bo")
	tm := b.dial("x", key, 80, 24)
	tm.expect("Lägg på")
	tm.never("[O]")
}

// En hel vandring, från salen till slutet och tillbaka till lobbyn.
func TestTowerWandering(t *testing.T) {
	tower := towertest.New(t)
	b := startBBSWith(t, os.Getenv("KODBOX_TEST_SPLIT") != "", towerOn(tower))
	_, key := b.member("Bo")
	tm := b.dial("x", key, 80, 24)
	tm.expect("[O] Ormtornet")
	tm.press("o")
	tm.expect("› Torn 1")
	tm.expect("väntar")

	// Boken går att läsa redan i salen.
	tm.press("b")
	tm.expect("Kom ut före solnedgången.")
	tm.press("\x1b[C\x1b[C")
	tm.expect("Kristallspindeln")
	tm.press("\x1b")
	tm.expect("› Torn 1")

	tm.press("\r")
	tm.expect("Vid tornets fot")
	tm.expect("Dagny Ekfot (du)")
	tm.press("\x1b[B")
	tm.expect("› Vakten")
	tm.press(" ")
	tm.expect("din önskan")
	tm.press("\r")

	// Inträdet står stort tills man lägger undan det.
	tm.expect("Du kliver in")
	tm.press("\r")
	tm.expect("Välj ditt drag")
	tm.expect("Ett välvt portrum.")
	tm.expect("║ @")
	tm.press("\x1b[A")
	tm.expect("Där är bara mur.")
	tm.press("\x1b[C")
	tm.expect("Strid: något blekt och mångbent (liv")
	tm.expect("Du gick österut.")
	tm.expect("Esc lämna")

	tm.press("v")
	tm.expect("Väskan är tom")
	tm.press("\x1b")
	tm.expect("Strid:")
	tm.press("l")
	tm.expect("Tidigare rundor")
	tm.expect("En kal hall.")
	tm.press("\x1b")
	tm.expect("Strid:")

	tm.press("\x1b[C")
	tm.expect("S tar skatt.")
	tm.press("s")
	tm.expect("+45 guld")
	tm.press("\x1b[D")
	tm.expect("Strid:")
	tm.press("\x1b[D")
	tm.expectGone("Strid:")
	tm.expect("Välj ditt drag")
	tm.press("\x1b[D")

	// Vinnaren står överst, vilken flik man än läser.
	tm.expect("★ Du vann med 45 guld!")
	tm.expect("★ Dagny Ekfot (du)  45 guld")
	tm.expect("Skattsökaren. Tog en näve ur kammaren.")
	tm.press("\x1b[C")
	tm.expect("[Krönikan]")
	tm.expect("Runda 4 · En näve ur kammaren")
	tm.expect("Skatten i kammaren")

	// Reprisen spelar sig själv, och går att stega i.
	tm.press("\x1b[C")
	tm.expect("Före vandringen")
	tm.expect("Runda 1 av")
	tm.press("\x1b[1~")
	tm.expect("Före vandringen  pausad")
	tm.expect("║ @")
	tm.press("\x1b[B\x1b[B\x1b[B\x1b[B")
	tm.expect("Dagny Ekfot: En näve ur kammaren")
	tm.press("\x1b[4~")
	tm.expect("Slutet")
	tm.expect("@ Dagny Ekfot 45 guld · ute")
	tm.expect("★ Du vann med 45 guld!")

	tm.press("\x1b[C")
	tm.expect("Så var det med den saken.")
	tm.press("\x1b[C")
	tm.expect("Du gick genom 3 rum.")
	tm.press("\x1b[C")
	tm.expect("[Tornet]")
	tm.expect("║ @    x   $│")
	tm.press("\r")
	tm.expect("Tryck Enter igen")
	tm.press("\r")
	tm.expect("Vid tornets fot")

	// Slutet går att läsa i lobbyn, också när de andra har röstat dit en.
	tm.expect("Förra vandringen: ★ Du vann")
	tm.press("r")
	tm.expect("[Tornet]")
	tm.press("\x1b")
	tm.expect("Vid tornets fot")
}

// Två spelar i samma torn, i en smal och en bred terminal.
func TestTowerTogetherAndNarrow(t *testing.T) {
	tower := towertest.New(t)
	b := startBBSWith(t, false, towerOn(tower))
	bo, boKey := b.member("Bo")
	_, ciaKey := b.member("Cia")
	wide, slim := b.dial("x", boKey, 80, 24), b.dial("x", ciaKey, 38, 20)
	for _, tm := range []*term{wide, slim} {
		tm.expect("[O] Ormtornet")
		tm.press("o")
		tm.expect("› Torn 1")
		tm.press("\r")
		tm.expect("Vid tornets fot")
	}
	wide.expect("Orvar Stentorp")
	wide.press("\r")
	slim.expect("1 av 2")
	slim.press("\r")
	for _, tm := range []*term{wide, slim} {
		tm.expect("Du kliver in")
		tm.press("\r")
		tm.expect("Här står också")
	}
	wide.press("\x1b[C")
	wide.expect("Drag: gå österut")
	slim.press(" ")
	slim.expect("Du väntar.")
	slim.press("\x1b[6~")
	slim.expect("PgUp till början")
	wide.expect("Strid:")
	slim.expectGone("Här står också")

	// Kontonamnen har aldrig lämnat Kodbox.
	for _, join := range tower.Joins() {
		if strings.Contains(join["name"], "Bo") || strings.Contains(join["name"], "Cia") {
			t.Fatalf("kontonamnet skickades: %v", join)
		}
	}

	// Sysop stänger av spelet för Bo, som hamnar i menyn genast.
	if err := b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureTower, false); err != nil {
		t.Fatal(err)
	}
	wide.expect("Lägg på")
	wide.expectGone("[O] Ormtornet")
}

func TestTowerLeaveAndComeBack(t *testing.T) {
	tower := towertest.New(t)
	b := startBBSWith(t, false, towerOn(tower))
	_, key := b.member("Bo")
	tm := b.dial("x", key, 80, 24)
	tm.expect("[O] Ormtornet")
	tm.press("o")
	tm.expect("› Torn 1")
	tm.press("\r")
	tm.expect("Vid tornets fot")
	tm.press("\r")
	tm.expect("Du kliver in")
	tm.press("\r\x1b[C")
	tm.expect("Strid:")
	tm.press("\x1b")
	tm.expect("Tryck Esc igen")
	tm.press("\x1b")
	tm.expect("du vandrade här")
	tm.press("\r")
	tm.expect("Strid:")

	tower.Close()
	tm.expect("Tryck Esc för att gå till salen.")
	tm.press("\x1b")
	tm.expect("Inga torn står i dimman")
	tm.press("n")
	tm.expect("Vid tornets fot")
}

// En omstart av Kodbox mitt i en vandring: samma vandrare, samma rum.
func TestTowerSurvivesRestart(t *testing.T) {
	tower := towertest.New(t)
	b := startSplitBBS(t, towerOn(tower))
	_, key := b.member("Bo")
	tm := b.dial("x", key, 80, 24)
	tm.expect("[O] Ormtornet")
	tm.press("o")
	tm.expect("› Torn 1")
	tm.press("\r")
	tm.expect("Vid tornets fot")
	tm.press("\r")
	tm.expect("Du kliver in")
	tm.press("\r\x1b[C")
	tm.expect("Strid:")
	b.stopBackend()
	tm.expect("Kodbox uppdateras")
	b.startBackend()
	tm.expect("Strid:")
	joins := tower.Joins()
	if len(joins) != 2 || joins[0]["marke"] != joins[1]["marke"] || joins[1]["name"] != "Dagny Ekfot" {
		t.Fatalf("det blev inte samma vandrare: %+v", joins)
	}
}
