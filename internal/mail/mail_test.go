package mail_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"kodbox/internal/mail"
	"kodbox/internal/mail/mailtest"
)

const plainMail = "From: Åsa Ek <asa@example.org>\r\nTo: bo@example.com\r\nSubject: =?utf-8?q?Hej_p=C3=A5_dig?=\r\n" +
	"Message-ID: <ett@example.org>\r\nDate: Sat, 26 Dec 2026 10:00:00 +0100\r\nContent-Type: text/plain; charset=utf-8\r\n" +
	"Content-Transfer-Encoding: 8bit\r\n\r\nHur går det med Kodbox?\r\n\r\nHälsningar Åsa\r\n"

const richMail = "From: Butiken <reklam@example.net>\r\nTo: bo@example.com\r\nSubject: Erbjudande\r\nMessage-ID: <tva@example.net>\r\n" +
	"Date: Sat, 26 Dec 2026 11:00:00 +0100\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=xx\r\n\r\n" +
	"--xx\r\nContent-Type: text/html; charset=iso-8859-1\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" +
	"<html><head><style>p{color:red}</style><title>x</title></head><body><h1>K=F6p nu</h1><p>Allt till <b>halva</b> priset.</p>" +
	"<script>alert(1)</script><img src=3D\"https://sp.example.net/pixel.gif\"><p><a href=3D\"https://example.net/kop\">Klicka h=E4r</a></p>" +
	"<ul><li>Ett</li><li>Tv=E5</li></ul></body></html>\r\n" +
	"--xx\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"kvitto.pdf\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
	"JVBERi0xLjQK\r\n--xx--\r\n"

func setup(t *testing.T) (*mailtest.Server, *mail.Client, mail.Account) {
	srv := mailtest.New(t)
	client := &mail.Client{TLS: srv.TLS, AllowLocal: true, Ports: map[int]int{993: srv.IMAPPort, 587: srv.SMTPPort}}
	account := mail.Account{Address: mailtest.Address, Name: "Bo", Username: mailtest.Address,
		IMAPHost: "localhost", IMAPPort: 993, SMTPHost: "localhost", SMTPPort: 587}
	return srv, client, account
}

func TestReadMail(t *testing.T) {
	srv, client, account := setup(t)
	ctx := context.Background()
	srv.Deliver(t, "INBOX", plainMail)
	srv.Deliver(t, "INBOX", richMail)

	if err := client.Check(ctx, account, "fel"); !errors.Is(err, mail.ErrLogin) {
		t.Fatalf("fel lösenord: %v", err)
	}
	if err := client.Check(ctx, account, mailtest.Password); err != nil {
		t.Fatal(err)
	}

	folders, err := client.Folders(ctx, account, mailtest.Password)
	if err != nil || len(folders) != 4 || folders[0].Role != "inbox" || folders[0].Total != 2 || folders[0].Unread != 2 {
		t.Fatalf("mappar: %+v, %v", folders, err)
	}
	list, total, err := client.List(ctx, account, mailtest.Password, "INBOX", 0, 20)
	if err != nil || total != 2 || len(list) != 2 {
		t.Fatalf("lista: %+v, %d, %v", list, total, err)
	}
	if list[0].Subject != "Erbjudande" || list[1].Subject != "Hej på dig" || list[1].From != "Åsa Ek" || list[1].Seen {
		t.Fatalf("lista, nyast först: %+v", list)
	}
	// Att lista märker inget som läst.
	if folders, _ := client.Folders(ctx, account, mailtest.Password); folders[0].Unread != 2 {
		t.Fatal("listningen märkte brev som lästa")
	}

	msg, err := client.Read(ctx, account, mailtest.Password, "INBOX", list[1].UID)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Text != "Hur går det med Kodbox?\n\nHälsningar Åsa" || msg.MessageID != "ett@example.org" || msg.ReplyTo != "asa@example.org" || msg.FromHTML {
		t.Fatalf("vanligt brev: %+v", msg)
	}
	if folders, _ := client.Folders(ctx, account, mailtest.Password); folders[0].Unread != 1 {
		t.Fatal("brevet märktes inte som läst")
	}

	rich, err := client.Read(ctx, account, mailtest.Password, "INBOX", list[0].UID)
	if err != nil {
		t.Fatal(err)
	}
	want := "Köp nu\n\nAllt till halva priset.\n\nKlicka här <https://example.net/kop>\n\n• Ett\n\n• Två"
	if rich.Text != want || !rich.FromHTML {
		t.Fatalf("HTML-brev:\n%q\nville ha\n%q", rich.Text, want)
	}
	if strings.Contains(rich.Text, "alert") || strings.Contains(rich.Text, "pixel") || strings.Contains(rich.Text, "color") {
		t.Fatal("skript, bilder eller stilmallar kom med")
	}
	if len(rich.Attachments) != 1 || rich.Attachments[0].Name != "kvitto.pdf" {
		t.Fatalf("bilagor: %+v", rich.Attachments)
	}

	// Sök, flagga, märk oläst och flytta till papperskorgen.
	found, err := client.Search(ctx, account, mailtest.Password, "INBOX", "Kodbox", 20)
	if err != nil || len(found) != 1 || found[0].UID != list[1].UID {
		t.Fatalf("sök: %+v, %v", found, err)
	}
	if err := client.SetFlag(ctx, account, mailtest.Password, "INBOX", list[1].UID, true, true); err != nil {
		t.Fatal(err)
	}
	if err := client.SetFlag(ctx, account, mailtest.Password, "INBOX", list[1].UID, false, false); err != nil {
		t.Fatal(err)
	}
	list, _, _ = client.List(ctx, account, mailtest.Password, "INBOX", 0, 20)
	if !list[1].Flagged || list[1].Seen {
		t.Fatalf("flaggor: %+v", list[1])
	}
	if err := client.MoveTo(ctx, account, mailtest.Password, "INBOX", list[0].UID, "trash"); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := client.List(ctx, account, mailtest.Password, "INBOX", 0, 20); total != 1 {
		t.Fatalf("efter flytt: %d brev i inkorgen", total)
	}
	if moved, total, _ := client.List(ctx, account, mailtest.Password, "Papperskorg", 0, 20); total != 1 || moved[0].Subject != "Erbjudande" {
		t.Fatalf("papperskorgen: %+v", moved)
	}
	if _, _, err := client.List(ctx, account, mailtest.Password, "Finns inte", 0, 20); !errors.Is(err, mail.ErrNoFolder) {
		t.Fatalf("mapp som saknas: %v", err)
	}
}

func TestSendMail(t *testing.T) {
	srv, client, account := setup(t)
	ctx := context.Background()
	to, err := mail.ParseRecipients("Åsa <asa@example.org>, cia@example.org")
	if err != nil || len(to) != 2 {
		t.Fatalf("mottagare: %v, %v", to, err)
	}
	for _, bad := range []string{"inte en adress", "a@b.se\r\nBcc: x@y.se"} {
		if _, err := mail.ParseRecipients(bad); err == nil {
			t.Fatalf("%q godtogs", bad)
		}
	}
	out := mail.Outgoing{To: to, Subject: "Sv: Hej på dig\r\nBcc: smyg@example.org", Text: "Det går bra!\n\nåäö\n.\nsista raden\n",
		InReplyTo: "ett@example.org"}
	if err := client.Send(ctx, account, "fel", out); !errors.Is(err, mail.ErrLogin) {
		t.Fatalf("fel lösenord: %v", err)
	}
	if err := client.Send(ctx, account, mailtest.Password, out); err != nil {
		t.Fatal(err)
	}
	sent := srv.Sent()
	if len(sent) != 1 || sent[0].From != mailtest.Address || len(sent[0].To) != 2 {
		t.Fatalf("skickat: %+v", sent)
	}
	raw := sent[0].Raw
	head, body, _ := strings.Cut(raw, "\r\n\r\n")
	for _, want := range []string{"In-Reply-To: <ett@example.org>", "References: <ett@example.org>", "Message-Id: <", "bo@example.com"} {
		if !strings.Contains(head, want) {
			t.Fatalf("huvudet saknar %q:\n%s", want, head)
		}
	}
	// Ämnet får inte kunna smyga in ett eget huvud.
	for _, line := range strings.Split(head, "\r\n") {
		if strings.HasPrefix(strings.ToLower(line), "bcc:") {
			t.Fatalf("ett huvud smögs in: %q", line)
		}
	}
	if !strings.Contains(body, "=C3=A5=C3=A4=C3=B6") || !strings.Contains(body, "sista raden") {
		t.Fatalf("texten: %q", body)
	}

	out.To = []string{"nej@example.com"}
	if err := client.Send(ctx, account, mailtest.Password, out); !errors.Is(err, mail.ErrRefused) {
		t.Fatalf("nekad mottagare: %v", err)
	}
}

func TestMailStaysOutside(t *testing.T) {
	// Utan AllowLocal går det inte att ansluta inåt, och andra portar än
	// e-postens går inte alls.
	client := &mail.Client{}
	account := mail.Account{Address: "bo@example.com", Username: "bo", IMAPHost: "localhost", IMAPPort: 993, SMTPHost: "localhost", SMTPPort: 587}
	if err := client.Check(context.Background(), account, "x"); !errors.Is(err, mail.ErrHost) {
		t.Fatalf("anslutning till den egna maskinen: %v", err)
	}
	if err := client.Send(context.Background(), account, "x", mail.Outgoing{To: []string{"a@b.se"}}); !errors.Is(err, mail.ErrHost) {
		t.Fatalf("SMTP till den egna maskinen: %v", err)
	}
	account.IMAPPort = 22
	if err := account.Validate(); !errors.Is(err, mail.ErrPort) {
		t.Fatalf("port 22: %v", err)
	}
	account.IMAPPort, account.IMAPHost = 993, "127.0.0.1/../x"
	if err := account.Validate(); !errors.Is(err, mail.ErrHost) {
		t.Fatalf("konstigt servernamn: %v", err)
	}
}
