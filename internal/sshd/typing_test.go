package sshd

import (
	"strings"
	"testing"
	"time"
)

// never kontrollerar att texten inte dyker upp under en stund som är
// flera gånger längre än det tar för ett utkast att nå fram.
func (tm *term) never(unwanted string) {
	tm.t.Helper()
	deadline := time.Now().Add(700 * time.Millisecond)
	for time.Now().Before(deadline) {
		if strings.Contains(tm.text(), unwanted) {
			tm.t.Fatalf("%q skulle inte synas. Skärmen:\n%s", unwanted, tm.text())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// twoInChat ger Åsa och Bo i chatten, i terminaler av given storlek.
func twoInChat(t *testing.T, cols, rows int) (b *bbs, åsa, bo *term) {
	b = startBBS(t, nil)
	_, åsaKey := b.member("Åsa")
	_, boKey := b.member("Bo")
	åsa, bo = b.dial("x", åsaKey, cols, rows), b.dial("x", boKey, cols, rows)
	for _, tm := range []*term{åsa, bo} {
		tm.expect("Lägg på")
		tm.press("c")
		tm.expect("Här är det tomt")
	}
	return b, åsa, bo
}

func TestLiveTyping(t *testing.T) {
	b, åsa, bo := twoInChat(t, 80, 24)

	bo.press("har du pro")
	åsa.expect("Bo skriver: har du pro▌")
	bo.press("vat å ä ö")
	åsa.expect("Bo skriver: har du provat å ä ö▌")
	if strings.Contains(bo.text(), "skriver:") {
		t.Fatalf("Bo ser sitt eget utkast:\n%s", bo.text())
	}

	// Suddar han allt försvinner utkastet.
	bo.press(strings.Repeat("\x7f", len([]rune("har du provat å ä ö"))))
	åsa.expectGone("Bo skriver")

	// Enter gör utkastet till en vanlig rad, och bara den sparas.
	bo.press("nu då")
	åsa.expect("Bo skriver: nu då▌")
	bo.press("\r")
	åsa.expect("Bo: nu då")
	åsa.expectGone("Bo skriver")
	history, err := b.core.History(b.sysop.ID, 1, 0, 10)
	if err != nil || len(history) != 1 || history[0].Body != "nu då" {
		t.Fatalf("historiken: %+v, %v", history, err)
	}
}

func TestLiveTypingCanBeHidden(t *testing.T) {
	b, åsa, bo := twoInChat(t, 80, 24)
	bo.expect("Ctrl+T dölj skrivande")

	bo.press("hemligt")
	åsa.expect("Bo skriver: hemligt▌")
	bo.press("\x14") // Ctrl+T
	bo.expect("Ditt skrivande är dolt")
	bo.expect("Ctrl+T visa skrivande")
	åsa.expectGone("Bo skriver")
	bo.press(" och mer")
	åsa.never("Bo skriver")
	bo.press("\r")
	åsa.expect("Bo: hemligt och mer") // raden kommer fram som vanligt

	// Valet sparas på kontot och gäller nästa gång också.
	account, err := b.core.Account(mustID(t, b, "Bo"))
	if err != nil || !account.HideTyping {
		t.Fatalf("valet sparades inte: %+v, %v", account, err)
	}
	bo.press("\x1b")
	bo.expect("Sedan sist")
	bo.press("c")
	bo.expect("Ctrl+T visa skrivande")
	bo.press("fortfarande dolt")
	åsa.never("Bo skriver")
	bo.press(strings.Repeat("\x7f", 20))

	// /skriv gör samma sak som Ctrl+T, och kommandon visas aldrig.
	bo.press("/skriv")
	åsa.never("skriver")
	bo.press("\r")
	bo.expect("Andra ser nu medan du skriver")
	bo.press("syns igen")
	åsa.expect("Bo skriver: syns igen▌")
}

func mustID(t *testing.T, b *bbs, name string) int64 {
	t.Helper()
	accounts, err := b.core.Accounts(b.sysop.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range accounts {
		if a.Name == name {
			return a.ID
		}
	}
	t.Fatalf("kontot %s finns inte", name)
	return 0
}

func TestLiveTypingFollowsChannelAndPresence(t *testing.T) {
	b, åsa, bo := twoInChat(t, 80, 24)
	if _, err := b.core.CreateChannel(b.sysop.ID, "kod", ""); err != nil {
		t.Fatal(err)
	}
	åsa.expect("#kod")

	// Byter Bo kanal följer utkastet med honom.
	bo.press("på väg")
	åsa.expect("Bo skriver: på väg▌")
	bo.press("\t")
	bo.expect("Chatt #kod")
	åsa.expectGone("Bo skriver")
	åsa.never("Bo skriver")
	åsa.press("\t")
	åsa.expect("Bo skriver: på väg▌")

	// Lämnar han chatten är utkastet borta.
	bo.press("\x1b")
	bo.expect("Sedan sist")
	åsa.expectGone("Bo skriver")

	// Och lägger han på mitt i en rad står den inte kvar.
	bo.press("c")
	bo.expect("Chatt #allmänt") // chatten öppnar där, Åsa står i #kod
	bo.press("\t")
	bo.expect("Chatt #kod")
	bo.press("halvfärd")
	åsa.expect("Bo skriver: halvfärd▌")
	bo.conn.Close() // linjen bryts utan att Bo hinner lägga på
	åsa.expectGone("Bo skriver")
}

func TestLiveTypingInNarrowTerminal(t *testing.T) {
	_, åsa, bo := twoInChat(t, 38, 20)
	long := "det här är en ganska lång rad som inte får plats på en smal skärm alls"
	bo.press(long)
	åsa.expect("skärm alls▌")
	var line string
	for _, l := range strings.Split(åsa.text(), "\n") {
		if strings.Contains(l, "Bo skriver: ") {
			line = strings.TrimRight(l, " ")
		}
	}
	if !strings.HasPrefix(line, "Bo skriver: …") || !strings.HasSuffix(line, "skärm alls▌") {
		t.Fatalf("utkastet ska visa slutet på en rad, fick %q", line)
	}
	if n := len([]rune(line)); n > 38 {
		t.Fatalf("utkastraden är %d tecken bred", n)
	}
	åsa.show("Chatt med utkast, 38x20")
}

func TestManyTypingAtOnce(t *testing.T) {
	b, åsa, _ := twoInChat(t, 80, 24)
	for _, name := range []string{"Cia", "Dan", "Eva", "Fia"} {
		_, key := b.member(name)
		tm := b.dial("x", key, 80, 24)
		tm.expect("Lägg på")
		tm.press("c")
		tm.expect("Här är det tomt")
		tm.press("hej från " + name)
	}
	åsa.expect("Cia skriver: hej från Cia▌")
	åsa.expect("Dan skriver: hej från Dan▌")
	åsa.expect("… och 2 till skriver")
	åsa.show("Många skriver samtidigt")
}
