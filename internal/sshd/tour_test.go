package sshd

import (
	"fmt"
	"strings"
	"testing"
)

// TestTour går igenom alla skärmar i en vanlig terminal och i en smal
// mobilterminal, och kontrollerar att det viktigaste syns i båda.
// Kör med -v för att se hur skärmarna ser ut:
//
//	go test -v -run Tour ./internal/sshd
func TestTour(t *testing.T) {
	for _, size := range []struct{ cols, rows int }{{80, 24}, {38, 20}} {
		t.Run(fmt.Sprintf("%dx%d", size.cols, size.rows), func(t *testing.T) {
			b := startBBS(t, nil)
			key := newSigner(t)
			b.core.CreateSysop("Åsa", key.PublicKey())
			bo, _ := b.member("Bo")
			chans, _ := b.core.Channels(bo.ID)
			b.core.CreateChannel(b.sysop.ID, "kodsnack", "Allt om kod")
			b.core.Post(bo.ID, chans[0].ID, "Hej Åsa! Är du där?")
			b.core.Post(b.sysop.ID, chans[0].ID, "Välkomna till Kodbox, allihop. Här pratar vi om allt möjligt, stort som smått.")

			guest := b.dial("x", newSigner(t), size.cols, size.rows)
			guest.expect("Kod:")
			guest.show("Kodskärmen")

			tm := b.dial("x", key, size.cols, size.rows)
			// I en bred terminal står chatten i en ruta, i en smal som
			// rader under "Sedan sist".
			unread := "#allmänt  2 nya rader"
			if size.cols >= 60 {
				unread = "Sedan sist i chatten · 2 olästa"
			}
			for _, want := range []string{"Välkommen, Åsa!", "Sedan sist", unread, "[C] Chatt", "[V] Vilka är inne", "[N] Mina nycklar", "[S] Sysop", "[L] Lägg på"} {
				tm.expect(want)
			}
			tm.show("Välkomstskärmen")

			tm.press("c")
			tm.expect("Bo: Hej Åsa! Är du där?")
			tm.expect("#kodsnack")
			tm.typeLine("Jadå, här är jag. Vad händer på Kodbox i kväll, är det någon som vill prata?")
			tm.expect("prata?")
			tm.show("Chatten")
			tm.press("\x1b")
			tm.expect("nget nytt")

			tm.press("v")
			tm.expect("1 inne just nu")
			tm.show("Vilka är inne")
			tm.press("\x1b")
			tm.expect("Sedan sist")

			tm.press("n")
			tm.expect("(den här)")
			tm.press("n")
			tm.expect("Nyckelkod:")
			if codePattern.FindString(tm.text()) == "" {
				t.Fatal("nyckelkoden får inte plats på en rad")
			}
			tm.show("Mina nycklar")
			tm.press("\x1b")
			tm.expect("Sedan sist")

			tm.press("s")
			tm.expect("[G] Logg")
			tm.press("i")
			tm.expect("Inbjudningskod:")
			if codePattern.FindString(tm.text()) == "" {
				t.Fatal("inbjudningskoden får inte plats på en rad")
			}
			tm.show("Sysop")
			tm.press("k")
			tm.expect("3 konton")
			tm.show("Sysop: konton")
			tm.press("\x1b")
			tm.expect("[G] Logg")
			tm.press("g")
			tm.expect("skapade")
			tm.show("Sysop: logg")
			tm.press("\x1b")
			tm.expect("[G] Logg")
			tm.press("\x1b")
			tm.expect("Sedan sist")

			tm.press("l")
			tm.expect("Tack för besöket, Åsa. Välkommen åter!")
			tm.expect("NO CARRIER")
			tm.expectHangUp()
			if tm.altScreen() {
				t.Fatal("terminalen lämnades i alternativskärmen")
			}
			if strings.Contains(tm.text(), "KODBOX ·") {
				t.Fatal("gränssnittet står kvar på skärmen efter Lägg på")
			}
			tm.show("Efter Lägg på")
		})
	}
}
