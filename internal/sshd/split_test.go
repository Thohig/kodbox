package sshd

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"kodbox/internal/config"
)

// hungUp säger om servern har lagt på.
func (tm *term) hungUp() bool {
	select {
	case <-tm.closed:
		return true
	default:
		return false
	}
}

func TestBackendRestartKeepsEveryoneOnTheLine(t *testing.T) {
	b := startSplitBBS(t, nil)
	åsaAccount, åsaKey := b.member("Åsa")
	_, boKey := b.member("Bo")

	åsa := b.dial("x", åsaKey, 80, 24)
	bo := b.dial("x", boKey, 38, 20)
	guest := b.dial("x", newSigner(t), 80, 24)
	åsa.expect("Lägg på")
	bo.expect("Lägg på")
	guest.expect("Kod:")
	åsa.press("c")
	åsa.expect("Här är det tomt")
	åsa.typeLine("Skrivet före uppdateringen")
	åsa.expect("Åsa: Skrivet före uppdateringen")
	// Bo skriver en rad som Åsa ser i chatten. Den ska räknas som läst
	// även efter omstarten.
	bo.press("c")
	bo.expect("Åsa: Skrivet före uppdateringen")
	bo.typeLine("Bo före")
	åsa.expect("Bo: Bo före")

	// Uppdateringen börjar: programmet bakom växeln stängs.
	b.stopBackend()
	for _, tm := range []*term{åsa, bo, guest} {
		tm.expect("Ett ögonblick, Kodbox uppdateras")
		if tm.altScreen() {
			t.Fatal("terminalen lämnades i alternativskärmen under väntan")
		}
	}
	// Det man skriver under tiden kastas. Annars hade det här L:et
	// hamnat i huvudmenyn efteråt och lagt på.
	åsa.press("l")
	time.Sleep(300 * time.Millisecond)

	// Den nya versionen startar.
	b.startBackend()
	åsa.expect("Chatt #allmänt") // Åsa stod i chatten och kommer tillbaka dit
	åsa.expect("Bo: Bo före")
	bo.expect("Chatt #allmänt")
	guest.expect("Kod:")
	time.Sleep(300 * time.Millisecond)
	for _, tm := range []*term{åsa, bo, guest} {
		if tm.hungUp() {
			t.Fatalf("linjen bröts av omstarten. Skärmen:\n%s", tm.text())
		}
	}
	if news, err := b.core.SinceLast(åsaAccount.ID, 1); err != nil || len(news) != 0 {
		t.Fatalf("läsmärket sparades inte före omstarten: %+v, %v", news, err)
	}
	if online := b.hub.Online(); len(online) != 2 {
		t.Fatalf("inne i den nya versionen: %+v", online)
	}

	// Allt fungerar som förut, och historiken finns kvar.
	åsa.expect("Åsa: Skrivet före uppdateringen")
	bo.expect("Åsa: Skrivet före uppdateringen")
	bo.typeLine("Skrivet efter")
	åsa.expect("Bo: Skrivet efter")

	// Och Lägg på lägger fortfarande på.
	åsa.press("\x1b")
	åsa.expect("Sedan sist")
	åsa.press("l")
	åsa.expect("NO CARRIER")
	åsa.expectHangUp()
}

func TestBackendCrashKeepsTheLine(t *testing.T) {
	b := startSplitBBS(t, nil)
	_, key := b.member("Åsa")
	tm := b.dial("x", key, 80, 24)
	tm.expect("Lägg på")
	tm.press("c")
	tm.expect("Här är det tomt")

	// Programmet försvinner utan att hinna städa terminalen.
	b.crashBackend()
	tm.expect("Ett ögonblick, Kodbox uppdateras")
	if tm.altScreen() {
		t.Fatal("växeln återställde inte terminalen efter kraschen")
	}
	// Efter en krasch vet ingen var sessionen stod, så den börjar om
	// i huvudmenyn.
	b.startBackend()
	tm.expect("Välkommen, Åsa!")
	if tm.hungUp() {
		t.Fatal("linjen bröts av kraschen")
	}
}

func TestBackendGoneTooLongHangsUp(t *testing.T) {
	b := startSplitBBS(t, func(cfg *config.Config) { cfg.RestartWaitSeconds = 1 })
	_, key := b.member("Åsa")
	tm := b.dial("x", key, 80, 24)
	tm.expect("Lägg på")

	b.stopBackend()
	tm.expect("Kodbox svarar inte just nu")
	tm.expect("NO CARRIER")
	tm.expectHangUp()
}

func TestCallingDuringRestartWaits(t *testing.T) {
	b := startSplitBBS(t, nil)
	_, key := b.member("Åsa")
	b.stopBackend()

	tm := b.dial("x", key, 80, 24)
	tm.expect("Ett ögonblick, Kodbox startar")
	b.startBackend()
	tm.expect("Välkommen, Åsa!")
}

func TestBanStillBreaksTheLineThroughTheGateway(t *testing.T) {
	b := startSplitBBS(t, nil)
	åsa, key := b.member("Åsa")
	tm := b.dial("x", key, 80, 24)
	tm.expect("Lägg på")

	if err := b.core.DisableAccount(b.sysop.ID, åsa.ID, ""); err != nil {
		t.Fatal(err)
	}
	tm.expect("kontot är avstängt")
	tm.expectHangUp() // växeln håller inte kvar en avstängd användare
}

// TestWindowResize körs på det sätt som KODBOX_TEST_SPLIT anger.
func TestWindowResize(t *testing.T) {
	b := startBBS(t, nil)
	_, key := b.member("Åsa")
	tm := b.dial("x", key, 38, 20)
	tm.expect("▓▒░ KODBOX ░▒▓")

	tm.mu.Lock()
	tm.emu.Resize(80, 24)
	tm.mu.Unlock()
	if err := tm.session.WindowChange(24, 80); err != nil {
		t.Fatal(err)
	}
	tm.expect("██╗")
	if strings.Contains(tm.text(), "▓▒░") {
		t.Fatal("den smala logotypen står kvar efter att fönstret blev större")
	}
}

func TestRestartComesBackToTheSamePlace(t *testing.T) {
	b := startSplitBBS(t, func(cfg *config.Config) { cfg.Limits.ChatMessages = 1000 })
	åsaAccount, åsaKey := b.member("Åsa")
	sysopKey := newSigner(t)
	if _, err := b.core.CreateSysop("Chef", sysopKey.PublicKey()); err != nil {
		t.Fatal(err)
	}
	kod, err := b.core.CreateChannel(b.sysop.ID, "kod", "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 250; i++ {
		if _, err := b.core.Post(b.sysop.ID, kod.ID, fmt.Sprintf("rad nummer %d", i)); err != nil {
			t.Fatal(err)
		}
	}

	// Åsa står i #kod, uppbläddrad förbi det som hämtas först, med en
	// halvskriven rad. Hon har en smal terminal.
	åsa := b.dial("x", åsaKey, 38, 20)
	åsa.expect("Lägg på")
	åsa.press("c")
	åsa.expect("rad nummer 250")
	for i := 0; i < 12; i++ {
		åsa.press("\x1b[5~") // PgUp
	}
	åsa.expect("äldre rader")
	time.Sleep(500 * time.Millisecond) // låt bläddringen stanna
	var top int
	if _, err := fmt.Sscanf(strings.SplitN(åsa.text(), "rad nummer ", 2)[1], "%d", &top); err != nil || top > 140 {
		t.Fatalf("Åsa ska stå förbi de 100 senaste raderna, översta raden är %d (%v)", top, err)
	}
	åsa.press("jag håller på att skr")
	åsa.expect("> jag håller på att skr")
	time.Sleep(300 * time.Millisecond)
	// Raden med vilka som är inne ändras när de andra ringer upp, och
	// hör inte till det som ska vara sig likt.
	screen := func() string {
		var lines []string
		for _, line := range strings.Split(åsa.text(), "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "Inne:") {
				lines = append(lines, line)
			}
		}
		return strings.Join(lines, "\n")
	}
	before := screen()

	// De andra står på var sin skärm.
	who, keys, sysop := b.dial("x", åsaKey, 80, 24), b.dial("x", åsaKey, 80, 24), b.dial("x", sysopKey, 80, 24)
	for tm, key := range map[*term]string{who: "v", keys: "n", sysop: "s"} {
		tm.expect("Lägg på")
		tm.press(key)
	}
	who.expect("Vilka är inne")
	keys.expect("Mina nycklar")
	sysop.expect("inbjudningskod")
	time.Sleep(200 * time.Millisecond)
	whoTitle, keysTitle, sysopTitle := firstLine(who), firstLine(keys), firstLine(sysop)

	b.stopBackend()
	åsa.expect("Ett ögonblick, Kodbox uppdateras")
	b.startBackend()

	åsa.expect("> jag håller på att skr")
	time.Sleep(300 * time.Millisecond)
	if after := screen(); after != before {
		t.Fatalf("skärmen före omstarten:\n%s\noch efter:\n%s", before, after)
	}
	for tm, title := range map[*term]string{who: whoTitle, keys: keysTitle, sysop: sysopTitle} {
		// Bara rubriken: det som står till höger om den kan ha ändrats.
		tm.expect(strings.SplitN(title, "  ", 2)[0])
	}

	// Raden går att skriva färdigt och skicka.
	åsa.press("iva\r")
	åsa.expect("Åsa: jag håller på att skriva")
	_ = åsaAccount
}

func firstLine(tm *term) string {
	return strings.TrimRight(strings.SplitN(tm.text(), "\n", 2)[0], " ")
}
