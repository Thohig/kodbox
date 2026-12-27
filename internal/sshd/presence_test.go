package sshd

import (
	"testing"
)

// TestUnreadEverywhereAndOnlineInChat: utanför chatten syns det när
// någon har skrivit, och i chatten syns vilka som är inne.
func TestUnreadEverywhereAndOnlineInChat(t *testing.T) {
	b := startBBS(t, nil)
	bo, boKey := b.member("Bo")
	cia, ciaKey := b.member("Cia")
	channels, _ := b.core.Channels(bo.ID)
	general := channels[0].ID

	tm := b.dial("x", boKey, 80, 24)
	tm.expect("[C] Chatt")
	tm.never("i chatten")

	// Cia skriver: Bo ser det i sidhuvudet, var han än är.
	if _, err := b.core.Post(cia.ID, general, "hej Bo"); err != nil {
		t.Fatal(err)
	}
	tm.expect("● 1 ny i chatten")
	tm.press("v")
	tm.expect("inne just nu")
	b.core.Post(cia.ID, general, "är du där?")
	tm.expect("● 2 nya i chatten")
	tm.show("Vilka är inne, med nytt i chatten")
	// Det man själv skriver räknas inte.
	b.core.Post(bo.ID, general, "från en annan enhet")
	tm.never("● 3")

	// I chatten är markeringen borta, och raden med vilka som är inne finns.
	tm.press("\x1b")
	tm.expect("[C] Chatt")
	tm.press("c")
	tm.expect("är du där?")
	tm.expect("Inne: Bo")
	tm.never("i chatten")
	ct := b.dial("x", ciaKey, 80, 24)
	ct.expect("[C] Chatt")
	tm.expect("Inne: Bo, Cia")
	tm.show("Chatten med vilka som är inne")
	ct.press("l")
	ct.expectHangUp()
	tm.expectGone("Bo, Cia")

	// Det lästa är läst: tillbaka i menyn finns ingen markering.
	tm.press("\x1b")
	tm.expect("[C] Chatt")
	tm.never("i chatten")

	// En borttagen rad räknas inte längre.
	m, _ := b.core.Post(cia.ID, general, "oj fel")
	tm.expect("● 1 ny i chatten")
	if err := b.core.DeleteMessage(b.sysop.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	tm.expectGone("i chatten")

	// Smalt: bara pricken och antalet, och många inne räknas i slutet.
	for _, name := range []string{"Daniella", "Evelina", "Fredrika", "Gunilla"} {
		_, key := b.member(name)
		b.dial("x", key, 80, 24).expect("[C] Chatt")
	}
	b.core.Post(cia.ID, general, "en till")
	nt := b.dial("x", boKey, 38, 20)
	nt.expect("● 1")
	nt.never("i chatten")
	nt.press("c")
	nt.expect("Inne: Bo, Daniella, Evelina")
	nt.expect("+2")
	nt.show("Chatten, smalt")
}
