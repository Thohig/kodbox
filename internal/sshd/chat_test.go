package sshd

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"kodbox/internal/config"
)

// expectGone väntar tills texten inte längre står på skärmen.
func (tm *term) expectGone(unwanted string) {
	tm.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !strings.Contains(tm.text(), unwanted) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	tm.t.Fatalf("%q står kvar. Skärmen:\n%s", unwanted, tm.text())
}

func TestChatInRealTime(t *testing.T) {
	b := startBBS(t, nil)
	_, åsaKey := b.member("Åsa")
	_, boKey := b.member("Bo")

	åsa := b.dial("x", åsaKey, 80, 24)
	bo := b.dial("x", boKey, 38, 20) // Bo sitter med mobilen
	åsa.expect("Lägg på")
	bo.expect("Lägg på")
	åsa.press("c")
	bo.press("c")
	åsa.expect("Här är det tomt")
	bo.expect("Här är det tomt")

	åsa.typeLine("Hej Bo! Smakar kräftorna på Öland än?")
	bo.expect("Åsa: Hej Bo! Smakar kräftorna på\n      Öland än?") // radbryts i den smala terminalen
	åsa.expect("Åsa: Hej Bo! Smakar kräftorna på Öland än?")

	bo.typeLine("Jajamän, över förväntan")
	åsa.expect("Bo: Jajamän, över förväntan")

	// Historiken finns kvar till nästa gång.
	åsa.press("\x03")
	åsa.expectHangUp()
	åsa = b.dial("x", åsaKey, 80, 24)
	åsa.expect("Lägg på")
	åsa.press("c")
	åsa.expect("Åsa: Hej Bo! Smakar kräftorna på Öland än?")
	åsa.expect("Bo: Jajamän, över förväntan")
}

func TestChatChannels(t *testing.T) {
	b := startBBS(t, nil)
	åsa, åsaKey := b.member("Åsa")
	bo, _ := b.member("Bo")
	kod, err := b.core.CreateChannel(b.sysop.ID, "kod", "Allt om kod")
	if err != nil {
		t.Fatal(err)
	}
	chans, _ := b.core.Channels(åsa.ID)
	general := chans[0].ID

	tm := b.dial("x", åsaKey, 80, 24)
	tm.expect("Lägg på")
	tm.press("c")
	tm.expect("Chatt #allmänt")

	// En rad i en annan kanal syns som en räknare, inte i den här kanalen.
	b.core.Post(bo.ID, kod.ID, "Någon som kan Go?")
	tm.expect("#kod (1)")
	if strings.Contains(tm.text(), "Någon som kan Go?") {
		t.Fatal("raden visades i fel kanal")
	}
	tm.press("\t")
	tm.expect("Chatt #kod")
	tm.expect("Bo: Någon som kan Go?")
	tm.expect("Allt om kod")
	tm.expectGone("#kod (1)")

	tm.typeLine("Jag kan lite")
	tm.expect("Åsa: Jag kan lite")
	if h, _ := b.core.History(åsa.ID, general, 0, 10); len(h) != 0 {
		t.Fatalf("raden hamnade i fel kanal: %+v", h)
	}

	// En kanal som skapas medan man är inne dyker upp direkt.
	b.core.CreateChannel(b.sysop.ID, "musik", "")
	tm.expect("#musik")
}

func TestChatCannotSendControlCodes(t *testing.T) {
	b := startBBS(t, nil)
	_, åsaKey := b.member("Åsa")
	bo, _ := b.member("Bo")
	chans, _ := b.core.Channels(bo.ID)

	tm := b.dial("x", åsaKey, 80, 24)
	tm.expect("Lägg på")
	tm.press("c")
	tm.expect("Här är det tomt")

	// Bo försöker rensa Åsas skärm och lämna alternativskärmen.
	b.core.Post(bo.ID, chans[0].ID, "före\x1b[2J\x1b[?1049l\x1b[31mefter\x07\u202e")
	tm.expect("Bo: före[2J[?1049l[31mefter")
	tm.expect("Chatt #allmänt") // skärmen är hel
	if !tm.altScreen() {
		t.Fatal("styrkoden slog igenom: terminalen lämnade alternativskärmen")
	}
}

func TestChatRateLimitAndLength(t *testing.T) {
	b := startBBS(t, func(l *config.Limits) {
		l.ChatMessages = 2
		l.ChatWindowSeconds = 60
		l.ChatMaxLength = 20
	})
	åsa, åsaKey := b.member("Åsa")
	tm := b.dial("x", åsaKey, 80, 24)
	tm.expect("Lägg på")
	tm.press("c")
	tm.expect("Här är det tomt")

	tm.typeLine("ett")
	tm.expect("Åsa: ett")
	tm.typeLine("två")
	tm.expect("Åsa: två")
	tm.typeLine("tre")
	tm.expect("för fort")
	tm.expect("> tre") // texten står kvar så att man kan försöka igen

	// Inmatningsfältet tar inte emot mer än maxlängden.
	tm.press(strings.Repeat("\x7f", 3) + strings.Repeat("å", 30))
	tm.expect("> " + strings.Repeat("å", 20))
	if strings.Contains(tm.text(), strings.Repeat("å", 21)) {
		t.Fatal("fältet tog emot för lång text")
	}
	chans, _ := b.core.Channels(åsa.ID)
	if h, _ := b.core.History(åsa.ID, chans[0].ID, 0, 10); len(h) != 2 {
		t.Fatalf("%d rader sparades, vill ha 2", len(h))
	}
}

func TestSysopDeletesChatLine(t *testing.T) {
	b := startBBS(t, nil)
	_, åsaKey := b.member("Åsa")
	sysopKey := newSigner(t)
	if _, err := b.core.CreateSysop("Vera", sysopKey.PublicKey()); err != nil {
		t.Fatal(err)
	}

	åsa := b.dial("x", åsaKey, 80, 24)
	vera := b.dial("x", sysopKey, 80, 24)
	åsa.expect("Lägg på")
	vera.expect("Lägg på")
	åsa.press("c")
	vera.press("c")
	åsa.expect("Här är det tomt")
	vera.expect("Här är det tomt")

	åsa.typeLine("en bra rad")
	åsa.typeLine("en dum rad")
	åsa.typeLine("en bra rad till")
	vera.expect("Åsa: en bra rad till")

	// En medlem kan inte ta bort något.
	åsa.typeLine("/radera")
	åsa.expect("bara sysop")

	// Sysop väljer den mellersta raden och tar bort den.
	vera.typeLine("/radera")
	vera.expect("Välj raden")
	vera.press("\x1b[A") // pil upp
	time.Sleep(50 * time.Millisecond)
	vera.press("\r")
	vera.expect("Raden är borttagen")

	for _, tm := range []*term{åsa, vera} {
		tm.expect("Åsa: [borttagen av sysop]")
		tm.expectGone("en dum rad")
		tm.expect("Åsa: en bra rad till")
	}
	log, _ := b.core.AuditLog(b.sysop.ID, 1)
	if len(log) != 1 || log[0].Action != "message.delete" || log[0].Actor != "Vera" {
		t.Fatalf("logg = %+v", log)
	}
}

func TestReadingChatClearsSinceLast(t *testing.T) {
	b := startBBS(t, nil)
	åsa, åsaKey := b.member("Åsa")
	bo, _ := b.member("Bo")
	chans, _ := b.core.Channels(åsa.ID)
	b.core.Post(bo.ID, chans[0].ID, "Läs mig")

	tm := b.dial("x", åsaKey, 80, 24)
	tm.expect("1 oläst")
	tm.press("c")
	tm.expect("Bo: Läs mig")
	tm.press("\x1b") // tillbaka till menyn
	tm.expect("nget nytt")

	// Det som kommer medan man läser räknas som läst även om man
	// lägger på mitt i chatten.
	tm.press("c")
	tm.expect("Bo: Läs mig")
	b.core.Post(bo.ID, chans[0].ID, "Och mig")
	tm.expect("Bo: Och mig")
	tm.press("\x03")
	tm.expectHangUp()
	if news, err := b.core.SinceLast(åsa.ID, 3); err != nil || len(news) != 0 {
		t.Fatalf("SinceLast efter Lägg på = %+v, %v", news, err)
	}

	// Det som kommer när man är borta är nytt nästa gång.
	b.core.Post(bo.ID, chans[0].ID, "Var tog du vägen?")
	tm = b.dial("x", åsaKey, 80, 24)
	tm.expect("1 oläst")
	tm.expect("Bo: Var tog du vägen?")
}

// thumbRow är raden där rullningslistens markör börjar, -1 utan list.
func thumbRow(tm *term) int {
	for i, line := range strings.Split(tm.text(), "\n") {
		if strings.Contains(line, "█") {
			return i
		}
	}
	return -1
}

func TestChatScrollback(t *testing.T) {
	b := startBBS(t, func(l *config.Limits) { l.ChatMessages = 1000 })
	åsa, åsaKey := b.member("Åsa")
	bo, _ := b.member("Bo")
	chans, _ := b.core.Channels(åsa.ID)
	for i := 1; i <= 250; i++ {
		b.core.Post(bo.ID, chans[0].ID, fmt.Sprintf("rad nummer %d.", i))
	}

	tm := b.dial("x", åsaKey, 80, 24)
	tm.expect("Lägg på")
	tm.press("c")
	tm.expect("Esc meny")
	tm.expect("rad nummer 250.")
	tm.show("Rullningslisten längst ner")
	if low := thumbRow(tm); low < 15 {
		t.Errorf("listen står på rad %d längst ner i historiken", low)
	}
	for i := 0; i < 20; i++ { // bläddra förbi allt som hämtades först
		tm.press("\x1b[5~") // PgUp
	}
	tm.expect("rad nummer 1.")
	tm.expect("äldre rader")
	if high := thumbRow(tm); high < 0 || high > 4 {
		t.Errorf("listen står på rad %d längst upp i historiken", high)
	}

	// Nya rader flyttar inte texten medan man läser gammalt.
	b.core.Post(bo.ID, chans[0].ID, "en ny rad")
	time.Sleep(100 * time.Millisecond)
	tm.expect("rad nummer 1.")
	for i := 0; i < 20; i++ {
		tm.press("\x1b[6~") // PgDn
	}
	tm.expect("Bo: en ny rad")
	tm.expectGone("äldre rader")
}

func TestHundredClientsAllGetTheMessages(t *testing.T) {
	b := startBBS(t, func(l *config.Limits) {
		l.ChatMessages = 1000
		l.SessionsPerAccount = 150
	})
	_, åsaKey := b.member("Åsa")
	bo, _ := b.member("Bo")
	chans, _ := b.core.Channels(bo.ID)

	var terms []*term
	for i := 0; i < 100; i++ { // kravet: 100 samtidiga
		tm := b.dial("x", åsaKey, 80, 24)
		tm.expect("Lägg på")
		tm.press("c")
		terms = append(terms, tm)
	}
	for _, tm := range terms {
		tm.expect("Här är det tomt")
	}
	for i := 1; i <= 40; i++ {
		if _, err := b.core.Post(bo.ID, chans[0].ID, fmt.Sprintf("rad %d.", i)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tm := range terms {
		tm.expect("Bo: rad 40.")
	}
}

// pause låter skärmen hinna ritas om mellan två tangenter.
func (tm *term) pause() { time.Sleep(60 * time.Millisecond) }

// waitFor väntar tills något har hänt på servern.
func (tm *term) waitFor(done func() bool) {
	tm.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if done() {
			return
		}
	}
	tm.t.Fatalf("det hände aldrig. Skärmen:\n%s", tm.text())
}
