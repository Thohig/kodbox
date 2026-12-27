package sshd

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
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
	b := startBBS(t, nil)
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
