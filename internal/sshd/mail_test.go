package sshd

import (
	"strings"
	"testing"

	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/mail"
	"kodbox/internal/mail/mailtest"
)

const letterOne = "From: =?utf-8?q?=C3=85sa_Ek?= <asa@example.org>\r\nTo: bo@example.com\r\nSubject: =?utf-8?q?Hej_p=C3=A5_dig?=\r\n" +
	"Message-ID: <ett@example.org>\r\nDate: Sat, 26 Dec 2026 10:00:00 +0100\r\nContent-Type: text/plain; charset=utf-8\r\n" +
	"Content-Transfer-Encoding: 8bit\r\n\r\nHur går det med Kodbox?\r\n\x1b[2J\x1b]0;kapad\x07farlig rad\r\n"

const letterTwo = "From: Butiken <reklam@example.net>\r\nTo: bo@example.com\r\nSubject: Erbjudande\r\nMessage-ID: <tva@example.net>\r\n" +
	"Date: Sat, 26 Dec 2026 11:00:00 +0100\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" +
	"<p>Allt till <b>halva</b> priset.</p><img src=\"https://sp.example.net/pixel.gif\"><script>alert(1)</script>\r\n"

func mailBBS(t *testing.T) (*bbs, *mailtest.Server) {
	srv := mailtest.New(t)
	b := startBBSWith(t, false, func(cfg *config.Config) { cfg.Mail.Enabled = true })
	*b.mail = mail.Client{TLS: srv.TLS, AllowLocal: true, Ports: map[int]int{993: srv.IMAPPort, 587: srv.SMTPPort}}
	srv.Deliver(t, "INBOX", letterOne)
	srv.Deliver(t, "INBOX", letterTwo)
	return b, srv
}

func TestMailOffByDefault(t *testing.T) {
	// Avstängt på servern: inget syns, och reglerna nekar.
	b := startBBS(t, nil)
	bo, key := b.member("Bo")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureMail, true)
	tm := b.dial("x", key, 80, 24)
	tm.expect("[L] Lägg på")
	tm.never("[E] Post")
	if err := b.core.MailEnabled(bo.ID); err != core.ErrMailOff {
		t.Fatalf("avstängt på servern: %v", err)
	}
}

func TestMail(t *testing.T) {
	b, srv := mailBBS(t)
	bo, key := b.member("Bo")
	cia, _ := b.member("Cia")

	// På servern men inte för kontot: av som standard.
	tm := b.dial("x", key, 80, 24)
	tm.expect("[L] Lägg på")
	tm.never("[E] Post")
	if err := b.core.SetMail(bo.ID, core.MailSettings{}, "x"); err != core.ErrFeatureOff {
		t.Fatalf("utan funktionen: %v", err)
	}
	if err := b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureMail, true); err != nil {
		t.Fatal(err)
	}
	tm.expect("[E] Post")
	tm.press("e")
	tm.expect("[K] Koppla brevlåda")

	// En leverantör som kräver inloggning i webbläsare nekas direkt.
	tm.press("k")
	tm.expect("Din e-postadress:")
	tm.typeLine("bo@outlook.com")
	tm.expect("Outlook.com kräver inloggning via webbläsare")

	setup := func(password string) {
		tm.press("k")
		tm.expect("Din e-postadress:")
		tm.typeLine("bo@example.com")
		tm.expect("aldrig ditt vanliga lösenord")
		tm.expect("IMAP-server")
		tm.typeLine("localhost")
		tm.expect("SMTP-server:")
		tm.typeLine("localhost")
		tm.expect("SMTP-port")
		tm.typeLine("\x7f\x7f\x7f587")
		tm.expect("Användarnamn:")
		tm.press("\r")
		tm.expect("Applösenord:")
		tm.press(password)
		tm.never(password)
		tm.press("\r")
	}
	setup("fel-losenord-xyz")
	tm.expect("godtar inte inloggningen")
	if _, err := b.core.MailSettingsOf(bo.ID); err != core.ErrNoMailSetup {
		t.Fatalf("en brevlåda som inte fungerar sparades: %v", err)
	}
	setup(mailtest.Password)
	tm.expect("Brevlådan är kopplad.")
	tm.expect("Inkorgen  2 olästa av 2")
	tm.expect("Papperskorg")
	tm.never(mailtest.Password)

	// Uppgifterna är Bos egna. Cia har inga, och loggen saknar lösenordet.
	if _, _, err := b.core.MailAccess(cia.ID); err != core.ErrFeatureOff {
		t.Fatalf("Cia utan funktionen: %v", err)
	}
	b.core.SetFeature(b.sysop.ID, cia.ID, core.FeatureMail, true)
	if _, _, err := b.core.MailAccess(cia.ID); err != core.ErrNoMailSetup {
		t.Fatalf("Cia utan brevlåda: %v", err)
	}
	log, _ := b.core.AuditLog(b.sysop.ID, 50)
	for _, entry := range log {
		if strings.Contains(entry.Detail+entry.Target, mailtest.Password) {
			t.Fatal("lösenordet står i loggen")
		}
	}

	// Lista och läs. Styrkoder i brevet tas bort.
	tm.press("\r")
	tm.expect("2 brev")
	tm.expect("Åsa Ek")
	tm.expect("Erbjudande")
	tm.show("Brevlistan")
	tm.press("\x1b[B\r")
	tm.expect("Hur går det med Kodbox?")
	tm.expect("farlig rad")
	tm.expect("Från:  Åsa Ek <asa@example.org>")
	// Styrtecknen är borta. Resten av koden står kvar som vanlig text
	// och kan inte längre göra något med terminalen.
	tm.expect("]0;kapadfarlig rad")
	tm.show("Ett brev")

	// Svara: mottagare och ämne är ifyllda, och brevet citeras.
	tm.press("s")
	tm.expect("Till (flera skiljs med komma):")
	tm.press("\r")
	tm.expect("Ämne:")
	tm.press("\r")
	tm.expect("> Hur går det med Kodbox?")
	tm.press("Tack, det går bra! åäö")
	tm.expect("Tack, det går bra! åäö")
	tm.show("Skriver svar")
	tm.press("\x13")
	tm.expect("Skicka brevet till asa@example.org? [J/N]")
	tm.press("j")
	tm.expect("Brevet är skickat.")
	sent := srv.Sent()
	if len(sent) != 1 || sent[0].To[0] != "asa@example.org" || !strings.Contains(sent[0].Raw, "In-Reply-To: <ett@example.org>") ||
		!strings.Contains(sent[0].Raw, "Hur g=C3=A5r det med Kodbox?") || !strings.Contains(sent[0].Raw, "Tack, det g=C3=A5r bra!") {
		t.Fatalf("skickat: %+v", sent)
	}

	// HTML-brev visas som text, och papperskorgen.
	tm.expect("2 brev")
	tm.press("\x1b[A\r")
	tm.expect("Allt till halva priset.")
	tm.expect("Bilder hämtas aldrig")
	tm.never("alert")
	tm.press("d")
	tm.expect("Brevet ligger i papperskorgen.")
	tm.expect("1 brev")

	// Sök.
	tm.press("/")
	tm.expect("Sök i INBOX:")
	tm.typeLine("Kodbox")
	tm.expect("1 träffar på \"Kodbox\"")
	tm.press("\x1b")
	tm.expect("1 brev")

	// Sysop slår av funktionen: nästa anrop nekas, och valet försvinner.
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureMail, false)
	if _, _, err := b.core.MailAccess(bo.ID); err != core.ErrFeatureOff {
		t.Fatalf("avslagen funktion: %v", err)
	}
	tm.press("\r")
	tm.expect("E-post går inte att använda här just nu.")
	tm.press(" ")
	tm.expect("[L] Lägg på")
	tm.never("[E] Post")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureMail, true)

	// Koppla loss: uppgifterna och lösenordet tas bort.
	tm.expect("[E] Post")
	tm.press("e")
	tm.expect("Brevlåda: bo@example.com")
	tm.press("x")
	tm.expect("Koppla loss brevlådan")
	tm.press("j")
	tm.expect("Brevlådan är bortkopplad")
	if _, err := b.core.SecretInfo(bo.ID, core.SecretMail); err != core.ErrNoSecret {
		t.Fatalf("lösenordet ligger kvar: %v", err)
	}
	if _, err := b.core.MailSettingsOf(bo.ID); err != core.ErrNoMailSetup {
		t.Fatalf("brevlådan ligger kvar: %v", err)
	}
}

func TestMailNarrow(t *testing.T) {
	b, _ := mailBBS(t)
	bo, key := b.member("Bo")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureMail, true)
	if err := b.core.SetMail(bo.ID, core.MailSettings{Address: mailtest.Address, Name: "Bo", Username: mailtest.Address,
		IMAPHost: "localhost", IMAPPort: 993, SMTPHost: "localhost", SMTPPort: 587}, mailtest.Password); err != nil {
		t.Fatal(err)
	}
	tm := b.dial("x", key, 38, 20)
	tm.expect("Post")
	tm.press("e")
	tm.expect("Inkorgen  2 olästa")
	tm.show("Mappar, smalt")
	tm.press("\r")
	tm.expect("Erbjudande")
	tm.show("Lista, smalt")
	tm.press("\x1b[B\r")
	tm.expect("Hur går det med Kodbox?")
	tm.show("Brev, smalt")
	tm.press("n")
	tm.never("Till (flera") // N är inget val när ett brev läses
}
