package sshd

import (
	"os"
	"strings"
	"testing"
	"time"

	"kodbox/internal/config"
	"kodbox/internal/ormtornet/towertest"
)

func partyBBS(t *testing.T, tower *towertest.Server) *bbs {
	return startBBSWith(t, os.Getenv("KODBOX_TEST_SPLIT") != "", func(cfg *config.Config) {
		towerOn(tower)(cfg)
		cfg.Limits.ChatMessages = 1000
	})
}

// En gemensam vandring, från /torn till raden om hur det gick.
func TestPartyWandering(t *testing.T) {
	tower := towertest.New(t)
	b := partyBBS(t, tower)
	_, boKey := b.member("Bo")
	_, ciaKey := b.member("Cia")
	bo, cia := b.dial("x", boKey, 80, 24), b.dial("x", ciaKey, 38, 24)
	for _, tm := range []*term{bo, cia} {
		tm.expect("Lägg på")
		tm.press("c")
		tm.expect("Här är det tomt")
	}
	bo.typeLine("/norr")
	bo.expect("Starta en med /torn")
	bo.press(strings.Repeat("\x7f", 10))
	bo.typeLine("/torn")
	for _, tm := range []*term{bo, cia} {
		tm.expect("Dagny Ekfot")
		tm.expect("Rösta om draget")
	}
	cia.expect("[torn] Bo startade")
	bo.show("Vandringen i chatten")
	cia.show("Vandringen, smalt")
	cia.typeLine("/torn")
	cia.expect("pågår redan")
	cia.press(strings.Repeat("\x7f", 10))

	// Under en vandring står rösterna först bland kommandona.
	bo.press("/")
	bo.expect("slå mot varelsen")
	bo.show("Kommandon under vandringen")
	bo.press("\x7f")
	bo.expectGone("slå mot varelsen")

	// Den som tycker något annat ändrar sig, och draget går när båda är klara.
	bo.typeLine("/norr")
	bo.expect("ingen dörr")
	bo.press(strings.Repeat("\x7f", 10))
	bo.typeLine("/öster")
	cia.expect("▸ /öster 1: Bo")
	bo.expect("/anfall (något blekt")
	bo.expect("Du gick österut.")
	bo.typeLine("/karta")
	bo.expect("Tryck en tangent")
	bo.expect("@")
	bo.show("Kartan")
	bo.press(" ")
	bo.expectGone("Tryck en tangent")

	for _, step := range [][2]string{{"/ö", "/ta (skatt)"}, {"/ta", "+45 guld"}, {"/v", "Du gick västerut."}, {"/v", "/väster (ut)"}} {
		bo.typeLine(step[0])
		cia.typeLine(step[0])
		bo.expect(step[1])
		bo.expect("Rösta om draget")
	}
	if acts := tower.Acts(); acts != "E E ta W W" {
		t.Errorf("dragen: %s", acts)
	}
	bo.typeLine("/väster")
	for _, tm := range []*term{bo, cia} {
		tm.expect("[torn] Bo ledde kanalen")
		tm.expectGone("╭─ Ormtornet")
	}
	bo.expect("och vann.")
	bo.expect("★ Dagny Ekfot kom ut med 45 guld")
	bo.show("Slutet")
	bo.typeLine("/karta")
	bo.expect("ingen karta")
}

// Flest röster vinner, och bara den som startade får avsluta.
func TestPartyVotesAndStop(t *testing.T) {
	tower := towertest.New(t)
	b := partyBBS(t, tower)
	var terms []*term
	for _, name := range []string{"Bo", "Cia", "Dan"} {
		_, key := b.member(name)
		tm := b.dial("x", key, 100, 30)
		tm.expect("Lägg på")
		tm.press("c")
		tm.expect("Här är det tomt")
		terms = append(terms, tm)
	}
	bo, cia, dan := terms[0], terms[1], terms[2]
	bo.typeLine("/torn")
	dan.expect("Rösta om draget")
	bo.typeLine("/vänta")
	cia.typeLine("/öster")
	dan.typeLine("/öster")
	dan.expect("Du gick österut.")
	dan.expect(" · /vänta Bo") // Cia och Dan kan komma fram i vilken ordning som helst
	if screen := dan.text(); !strings.Contains(screen, "Förra: /öster Cia, Dan") && !strings.Contains(screen, "Förra: /öster Dan, Cia") {
		t.Errorf("förra rundans röster saknas:\n%s", screen)
	}
	dan.show("Rundan efter")
	if acts := tower.Acts(); acts != "E" {
		t.Errorf("dragen: %s", acts)
	}
	tower.Drop() // nätet hackar: samma vandrare kommer tillbaka
	time.Sleep(200 * time.Millisecond)
	dan.typeLine("/öster")
	dan.expect("/ta (skatt)")
	cia.typeLine("/torn sluta")
	cia.expect("bara den som startade")
	bo.typeLine("/torn sluta")
	dan.expect("[torn] Bo lämnade tornet i förtid.")
	dan.expectGone("╭─ Ormtornet")
	if joins := tower.Joins(); len(joins) != 2 || joins[0]["marke"] != joins[1]["marke"] {
		t.Errorf("gick in som %v", joins)
	}
}

// TestPartyLive styr en vandrare från chatten i en riktig tornväktare. Se
// TestTowerLive för hur den startas.
func TestPartyLive(t *testing.T) {
	url := os.Getenv("KODBOX_TOWER")
	if url == "" {
		t.Skip("KODBOX_TOWER är inte satt")
	}
	b := startBBSWith(t, false, func(cfg *config.Config) {
		cfg.Ormtornet.Server, cfg.Limits.ChatMessages = url, 1000
	})
	_, boKey := b.member("Bo")
	_, ciaKey := b.member("Cia")
	bo, cia := b.dial("x", boKey, 100, 30), b.dial("x", ciaKey, 38, 24)
	for _, tm := range []*term{bo, cia} {
		tm.expect("Lägg på")
		tm.press("c")
		tm.expect("Här är det tomt")
	}
	bo.typeLine("/torn")
	bo.waitLong("Rösta om draget")
	moves := []string{"/öster", "/söder", "/väster", "/norr", "/ta"}
	for i := 0; !strings.Contains(bo.text(), "ledde kanalen"); i++ {
		if i > 300 {
			t.Fatalf("vandringen tog aldrig slut:\n%s", bo.text())
		}
		if screen := bo.text(); strings.Contains(screen, "Rösta om draget") {
			move := moves[(i/3+i)%len(moves)]
			if strings.Contains(screen, "/anfall (") {
				move = "/anfall"
			}
			for _, tm := range []*term{bo, cia} {
				tm.press("\x15" + move + "\r") // Ctrl+U tömmer raden
			}
		}
		time.Sleep(200 * time.Millisecond)
		if i%25 == 7 {
			t.Logf("runt varv %d\n%s\n%s", i, bo.text(), cia.text())
		}
	}
	cia.expect("ledde kanalen")
	t.Logf("slutet\n%s\n%s", bo.text(), cia.text())
}

// TestPartyTakeoverLive: röstar ingen tar tornet över, nästa röst tar
// tillbaka vandraren, och efter tio tysta rundor är vandringen slut.
func TestPartyTakeoverLive(t *testing.T) {
	url := os.Getenv("KODBOX_TOWER")
	if url == "" {
		t.Skip("KODBOX_TOWER är inte satt")
	}
	b := startBBSWith(t, false, func(cfg *config.Config) {
		cfg.Ormtornet.Server, cfg.Limits.ChatMessages = url, 1000
	})
	_, key := b.member("Bo")
	bo := b.dial("x", key, 100, 30)
	bo.expect("Lägg på")
	bo.press("c")
	bo.expect("Här är det tomt")
	bo.typeLine("/torn")
	bo.waitLong("Rösta om draget")
	// Två hela rundor, och på en riktig server är de upp till 40 sekunder.
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end) && !strings.Contains(bo.text(), "Tornet styr stegen"); time.Sleep(50 * time.Millisecond) {
		if strings.Contains(bo.text(), "svarar inte") {
			t.Fatalf("förbindelsen bröts\n%s", bo.text())
		}
	}
	bo.expect("Tornet styr stegen")
	t.Logf("tornet styr\n%s", bo.text())
	bo.typeLine("/vänta")
	bo.expect("/vänta")
	bo.waitLong("Rösta om draget")
	bo.never("Tornet styr stegen")
	t.Logf("tillbaka\n%s", bo.text())
	for end := time.Now().Add(50 * time.Second); time.Now().Before(end) && !strings.Contains(bo.text(), "Ingen hade röstat"); {
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("slutet\n%s", bo.text())
	bo.expect("Ingen hade röstat")
}
