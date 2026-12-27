package sshd

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kodbox/internal/config"
	"kodbox/internal/core"
)

func TestBoardScreens(t *testing.T) {
	b := startBBS(t, nil)
	_, boKey := b.member("Bo")
	_, ciaKey := b.member("Cia")
	bo, cia := b.dial("x", boKey, 100, 44), b.dial("x", ciaKey, 38, 24)
	bo.expect("Tavlan är tom")
	bo.expect("[A] Anslagstavla")
	cia.expect("Lägg på")

	// Bo skriver en lapp. Texten står kvar om man ångrar sig om att slänga.
	bo.press("a")
	bo.expect("sätt upp den första lappen")
	bo.press("n")
	bo.expect("Rubrik:")
	bo.typeLine("Vandra ikväll?")
	bo.expect("Ctrl+S")
	bo.press("Vi ses klockan åtta")
	bo.expect("klockan åtta")
	bo.press("\x1b")
	bo.expect("Slänga det du har skrivit?")
	bo.press("n")
	bo.expectGone("Slänga")
	bo.press("\x13")
	bo.expect("Lappen sitter på tavlan.")
	bo.show("Tavlan")

	// Cia ser den under Sedan sist i sin smala terminal, och svarar.
	cia.expect("1 lapp med nytt")
	cia.show("Menyn, smalt")
	cia.press("a")
	cia.expect("● Vandra ikväll?")
	cia.press("\r")
	cia.expect("Vi ses klockan åtta")
	cia.press("r")
	cia.expect("Svar på: Vandra")
	cia.press("jag är med")
	cia.expect("jag är med")
	cia.press("\x13")
	cia.expect("Svaret är skickat.")
	cia.show("Lappen, smalt")

	// Bo får en prick i rutan på menyn.
	bo.expect("● Vandra ikväll?")
	bo.press("\x1b")
	bo.expect("Anslagstavlan · 1 med nytt")
	bo.expect("Servern")
	bo.expect("Nytt i Kodbox")
	bo.show("Menyn med rutan")
	bo.press("a")
	bo.expect("KODBOX · Anslagstavla") // rutan på menyn visar också "1 svar"
	bo.expect("1 svar")
	bo.press("\r")
	bo.expect("jag är med")
	bo.show("Lappen")
	if strings.Contains(bo.text(), "T ta bort") {
		bo.press("t")
		bo.expect("Ta bort lappen?")
		bo.press("j")
		bo.expect("Lappen är borttagen.")
		cia.expect("Lappen är borttagen.")
	} else {
		t.Fatalf("ingen tangent för att ta bort:\n%s", bo.text())
	}
}

func TestChatFunScreens(t *testing.T) {
	b := startBBS(t, func(l *config.Limits) { l.ChatMessages = 1000 })
	_, boKey := b.member("Bo")
	_, ciaKey := b.member("Cia")
	bo, cia := b.dial("x", boKey, 80, 24), b.dial("x", ciaKey, 38, 24)
	for _, tm := range []*term{bo, cia} {
		tm.expect("Lägg på")
		tm.press("c")
		tm.expect("Här är det tomt")
	}
	bo.typeLine("/tärning 2t6")
	cia.expect("[tärning] Bo slår 2t6:")
	bo.expectGone("/tärning")
	bo.typeLine("/räkna 1250 * 1,25")
	cia.expect("[räkna] Bo: 1250 * 1,25 = 1562,5")
	bo.typeLine("/räkna 1/0")
	bo.expect("dela med noll")
	bo.press(strings.Repeat("\x7f", 10))
	bo.typeLine("/slant")
	cia.expect("[slant] Bo singlar slant: k")
	bo.typeLine("/kram Cia")
	cia.expect("* Bo kramar Cia")
	bo.typeLine("/jag slår 2t6: 6 + 6 = 12")
	cia.expect("* Bo slår 2t6: 6 + 6 = 12")
	bo.typeLine("/fråga Mat? pizza, sushi")
	cia.expect("[omröstning] Bo frågar: Mat?")
	cia.typeLine("/rösta 2")
	bo.expect("2. sushi  ██████████ 1")
	bo.expect("1 röst ·")
	bo.show("Chatten med tärning och omröstning")
	cia.show("Samma, smalt")
	bo.typeLine("/klar")
	cia.expect("Avslutad · 1 röst")
	bo.typeLine("/tärning hej")
	bo.expect("skriv till exempel /tärning")
	bo.press(strings.Repeat("\x7f", 14))
	bo.typeLine("/hjälp")
	bo.expect("singla slant")
	bo.show("Hjälpen")
	bo.press("x")
	bo.expectGone("starta en omröstning")
	bo.never("> x")
}

// TestQuietProjectChannel: en projektkanal utan något nytt på ett dygn
// döljs, går att öppna med /kanaler och kommer tillbaka när något händer.
func TestQuietProjectChannel(t *testing.T) {
	b := startBBS(t, nil)
	bo, boKey := b.member("Bo")
	p, err := b.core.CreateProject(bo.ID, "robot", "")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(b.dataDir, "kodbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	age := func() {
		t.Helper()
		for _, query := range []string{`UPDATE channels SET created_at = created_at - 90000 WHERE project_id = ?1`,
			`UPDATE messages SET created_at = created_at - 90000 WHERE channel_id IN (SELECT id FROM channels WHERE project_id = ?1)`} {
			if _, err := db.Exec(query, p.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	tm := b.dial("x", boKey, 80, 24)
	tm.expect("[C] Chatt")
	tm.press("c")
	tm.expect("#robot")
	age()
	tm.press("\x1b")
	tm.expect("[C] Chatt")
	tm.press("c")
	tm.expect("#allmänt")
	tm.never("#robot")

	tm.typeLine("/kanaler")
	tm.expect("#robot  dold")
	tm.show("Alla kanaler")
	tm.press("\x1b[B")
	tm.expect("› #robot")
	tm.press("\r")
	tm.expect("Chatt #robot")
	tm.press("\x1b")
	tm.expect("[C] Chatt")
	tm.press("c")
	tm.expect("Chatt #allmänt")
	tm.never("#robot")

	channels, _ := b.core.Channels(bo.ID)
	if _, err := b.core.Post(bo.ID, channels[len(channels)-1].ID, "nu händer det"); err != nil {
		t.Fatal(err)
	}
	tm.expect("#robot")
}

// waitLong är som expect men har tålamod med det som ska ta tid.
func (tm *term) waitLong(want string) {
	tm.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if strings.Contains(tm.text(), want) {
			return
		}
	}
	tm.expect(want)
}

func TestPythonInChat(t *testing.T) {
	b, dir := boxBBS(t, 1)
	bo, boKey := b.member("Bo")
	_, ciaKey := b.member("Cia")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureRun, true)
	tm, cia := b.dial("x", boKey, 80, 24), b.dial("x", ciaKey, 38, 24)
	for _, x := range []*term{tm, cia} {
		x.expect("Lägg på")
		x.press("c")
		x.expect("Här är det tomt")
	}
	tm.typeLine("/python sum(range(1, 101))")
	cia.expect("[python] Bo: sum(range(1, 101))")
	cia.expect("5050")
	tm.expectGone("Python kör")
	tm.typeLine("/python x = 'å\"$HOME'; print(x); len(x)")
	tm.expect("[python] Bo: x = ")
	tm.expect("  7 ")
	tm.typeLine("/python 1/0")
	tm.expect("  ZeroDivisionError: division by zero")
	tm.never("Traceback")
	tm.typeLine("/python print(")
	tm.expect("SyntaxError:")
	tm.typeLine("/python import os; os.listdir('.')")
	tm.expect("['kod.py']")
	tm.show("Python i chatten")

	// En oändlig loop som skriver hela tiden avbryts, och bara slutet visas.
	// Under tiden går det inte att starta en till.
	tm.typeLine("/python while True: print('x' * 500)")
	tm.expect("Python kör")
	tm.typeLine("/python 1") // direkt efter, innan containern finns
	tm.expect("Vänta tills den är klar")
	tm.waitLong("Avbruten efter 10 sekunder")
	history, _ := b.core.History(bo.ID, 1, 0, 1)
	if rows := strings.Count(history[0].Detail, "\n"); rows > 14 || len(history[0].Detail) > 3000 {
		t.Errorf("för lång utskrift i chatten: %d rader, %d byte", rows, len(history[0].Detail))
	}

	// Cia har inte Köra kod. Texten står kvar.
	cia.typeLine("/python 1+1")
	cia.expect("> /python 1+1")
	cia.never("[python] Cia")
	log, _ := os.ReadFile(filepath.Join(dir, "log"))
	for _, want := range []string{"--name kodbox-once-p0-a", "--network none", "--read-only", "--timeout 10"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("podman fick inte %s", want)
		}
	}
	if left, _ := os.ReadDir(filepath.Join(dir, "c")); len(left) != 0 {
		t.Errorf("containrar kvar: %v", left)
	}
}

func TestFilmInChat(t *testing.T) {
	b, dir := boxBBS(t, 1)
	bo, boKey := b.member("Bo")
	_, ciaKey := b.member("Cia")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureRun, true)
	tm, cia := b.dial("x", boKey, 80, 24), b.dial("x", ciaKey, 38, 24)
	for _, x := range []*term{tm, cia} {
		x.expect("Lägg på")
		x.press("c")
		x.expect("Här är det tomt")
	}
	// Båda ser bilderna efter varandra, på samma plats.
	tm.typeLine("/film ['ruta %d av 8' % n for n in range(1, 9)]")
	for _, n := range []string{"2", "5", "8"} {
		tm.expect("  ruta " + n + " av 8")
		cia.expect("  ruta " + n + " av 8")
	}
	tm.never("  ruta 7 av 8")
	tm.typeLine("/film print('a'); bild(); print('b\\nc'); bild(); 1/0")
	tm.expect("  ZeroDivisionError: division by zero")
	tm.typeLine("/film while True: bild('x' * 500)") // stoppas av antalet bilder
	tm.expect("[film] Bo: while True")
	history, _ := b.core.History(bo.ID, 1, 0, 1)
	if m := history[0]; m.Kind != core.KindFilm || m.Detail != strings.Repeat("x", 100) || m.Frames != nil {
		t.Errorf("sparat: %+v", m)
	}
	cia.typeLine("/film ['a']")
	cia.expect("> /film ['a']")
	if left, _ := os.ReadDir(filepath.Join(dir, "c")); len(left) != 0 {
		t.Errorf("containrar kvar: %v", left)
	}
}

// Rutan med kommandon kommer när man skriver / och går när man suddar.
func TestCommandBoxInChat(t *testing.T) {
	b := startBBSWith(t, os.Getenv("KODBOX_TEST_SPLIT") != "", nil)
	_, key := b.member("Bo")
	for _, size := range [][2]int{{80, 24}, {38, 20}, {80, 12}} {
		tm := b.dial("x", key, size[0], size[1])
		tm.expect("KODBOX · Huvudmeny")
		tm.press("c")
		tm.expect("Här är det tomt")
		tm.press("/")
		tm.expect("/tärning 2t6")
		if framed := strings.Contains(tm.text(), "Kommandon · "); framed != (size[1] > 12) {
			t.Errorf("%v: ram %v", size, framed)
		}
		tm.show("Rutan")
		tm.press("rä")
		tm.expect("/räkna 1250")
		tm.expectGone("/tärning")
		tm.press("\x7f\x7f\x7f")
		tm.expectGone("/räkna")
		tm.press("\x1b")
		tm.expect("KODBOX · Huvudmeny")
	}
}
