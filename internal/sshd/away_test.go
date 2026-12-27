package sshd

import (
	"testing"
	"time"
)

// TestAway: den som är stilla visas som borta av sig själv, /borta gör
// det direkt, och första tangenten tar en tillbaka.
func TestAway(t *testing.T) {
	b := startBBS(t, nil)
	bo, boKey := b.member("Bo")
	cia, ciaKey := b.member("Cia")
	channels, _ := b.core.Channels(bo.ID)
	general := channels[0].ID

	tm := b.dial("x", boKey, 80, 24)
	tm.expect("[C] Chatt")
	tm.press("c")
	tm.expect("│ Inne (1)")
	ct := b.dial("x", ciaKey, 80, 24)
	ct.expect("[C] Chatt")
	ct.press("c")
	ct.expect("│ Inne (2)")

	// /borta med en orsak: Cia ser det i chatten och under Vilka är inne.
	tm.typeLine("/borta lunch \x1b[31m")
	tm.expect("Borta. En tangent tar dig tillbaka.")
	ct.expect("│ Bo borta")
	ct.expect("│   lunch")
	ct.show("Chatten med listan, Bo är borta")
	if online := b.hub.Online(); !online[0].Away || online[0].Reason != "lunch" || online[1].Away {
		t.Fatalf("närvaro = %+v", online)
	}
	ct.press("\x1b")
	ct.expect("[C] Chatt")
	ct.press("v")
	ct.expect("borta sedan")
	ct.expect(": lunch")
	ct.show("Vilka är inne, med en som är borta")

	// Det som skrivs under tiden räknas, och första tangenten tar Bo tillbaka.
	b.core.Post(cia.ID, general, "ett")
	b.core.Post(cia.ID, general, "två")
	tm.expect("Cia: två")
	tm.press("h")
	tm.expect("Välkommen tillbaka. 2 nya rader medan du var borta.")
	tm.expect("> h")
	ct.expectGone("borta sedan")
	if online := b.hub.Online(); online[0].Away || online[0].Reason != "" {
		t.Fatalf("närvaro efter återkomsten = %+v", online)
	}
	tm.show("Tillbaka")

	// Stilla länge nog: borta av sig själv, tills nästa tangent.
	b.hub.WatchIdle(300 * time.Millisecond)
	ct.expect("borta sedan")
	tm.expect("│ Bo borta")
	tm.expect("│ Cia borta")
	ct.press("\x1b")
	ct.expect("[C] Chatt")
	tm.expectGone("Cia borta")
	tm.expect("│ Bo borta")
	b.hub.WatchIdle(time.Hour)

	// Inne från två enheter: borta först när båda är det.
	tm.press("\x7f") // en tangent: Bo är tillbaka
	tm.expect("Välkommen tillbaka.")
	second := b.dial("x", boKey, 38, 20)
	second.expect("Lägg på")
	tm.typeLine("/borta")
	tm.expect("En tangent tar dig tillbaka")
	if online := b.hub.Online(); online[0].Away {
		t.Fatal("Bo visas som borta fast en av hans enheter är aktiv")
	}
	second.press("c")
	second.expect("Inne: Bo, Cia")
	second.typeLine("/borta")
	second.expect("Bo (borta)")
	second.show("Chatten, smalt, borta")
}
