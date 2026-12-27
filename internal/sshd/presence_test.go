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
	tm.never("●")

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
	tm.expect("│ Inne (1)")
	tm.never("●")
	ct := b.dial("x", ciaKey, 80, 24)
	ct.expect("[C] Chatt")
	tm.expect("│ Inne (2)")
	tm.expect("│ Cia")
	tm.show("Chatten med vilka som är inne")
	ct.press("l")
	ct.expectHangUp()
	tm.expect("│ Inne (1)")
	tm.expectGone("│ Cia")

	// Det lästa är läst: tillbaka i menyn finns ingen markering.
	tm.press("\x1b")
	tm.expect("[C] Chatt")
	tm.never("●")

	// En borttagen rad räknas inte längre.
	m, _ := b.core.Post(cia.ID, general, "oj fel")
	tm.expect("● 1 ny i chatten")
	if err := b.core.DeleteMessage(b.sysop.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	tm.expectGone("●")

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

// TestMenuShowsWhatOthersDo: huvudmenyn visar vad de andra gör, direkt
// när de byter skärm, utan namn på projekt eller kanaler.
func TestMenuShowsWhatOthersDo(t *testing.T) {
	b := startBBS(t, nil)
	_, boKey := b.member("Bo")
	cia, ciaKey := b.member("Cia")
	_, err := b.core.CreateProject(cia.ID, "hemligt", "")
	if err != nil {
		t.Fatal(err)
	}
	tm := b.dial("x", boKey, 80, 24)
	tm.expect("Du är ensam här just nu.")
	nt := b.dial("x", boKey, 38, 20)
	nt.expect("Huvudmeny")

	ct := b.dial("x", ciaKey, 80, 24)
	ct.expect("Bo på huvudmenyn")
	tm.expect("Cia på huvudmenyn")
	ct.press("p")
	ct.expect("hemligt")
	tm.expect("Cia tittar på projekt")
	nt.expect("Cia tittar på projekt")
	ct.press("\r")
	ct.expect("[H] Historik")
	tm.never("hemligt")
	ct.press("\x1b")
	ct.expect("Enter öppna")
	ct.press("\x1b")
	ct.expect("[C] Chatt")
	ct.press("c")
	tm.expect("Cia chattar")
	nt.expect("Cia chattar")
	tm.show("Huvudmenyn med vad andra gör")
	nt.show("Huvudmenyn med vad andra gör, smalt")
	tm.press("v")
	tm.expect("Cia  chattar  sedan")
	tm.show("Vilka är inne, med vad de gör")
	tm.press("\x1b")
	tm.expect("Cia chattar")
	ct.typeLine("/borta")
	tm.expect("Cia är borta")
	ct.press("x")
	tm.expect("Cia chattar")
	ct.press("\x1b")
	ct.expect("[L] Lägg på")
	ct.press("l")
	tm.expectGone("Cia")
}

// TestChimeWhenSomeoneCalls: terminalen plingar när någon ringer upp,
// bara för den som har valt det.
func TestChimeWhenSomeoneCalls(t *testing.T) {
	b := startBBS(t, nil)
	_, boKey := b.member("Bo")
	_, ciaKey := b.member("Cia")
	_, danKey := b.member("Dan")
	_, evaKey := b.member("Eva")
	bo, cia := b.dial("x", boKey, 80, 24), b.dial("x", ciaKey, 38, 20)
	cia.expect("Huvudmeny")
	bo.expect("Cia på huvudmenyn")
	if n := bo.bells.Load(); n != 0 {
		t.Fatalf("det plingade %d gånger utan att Bo har valt det", n)
	}
	bo.press("v")
	bo.expect("P slå på pling")
	bo.press("p")
	bo.expect("Det plingar när någon ringer upp.")
	bo.waitFor(func() bool { return bo.bells.Load() == 1 })
	bo.show("Vilka är inne, med pling")
	bo.press("\x1b")
	bo.expect("[C] Chatt")

	b.dial("x", danKey, 80, 24).expect("Huvudmeny")
	bo.waitFor(func() bool { return bo.bells.Load() == 2 })
	if n := cia.bells.Load(); n != 0 {
		t.Fatalf("det plingade hos Cia: %d", n)
	}

	// Valet följer kontot och går att stänga av.
	bo.press("v")
	bo.expect("P stäng av pling")
	bo.press("p")
	bo.expect("Plinget är avstängt.")
	b.dial("x", evaKey, 80, 24).expect("Huvudmeny")
	bo.expect("Eva")
	bo.pause()
	if n := bo.bells.Load(); n != 2 {
		t.Fatalf("det plingade fast det är avstängt: %d", n)
	}
}
