package mail

import "strings"

// Uppgifterna nedan är kontrollerade mot leverantörernas egna
// hjälpsidor 2026-12-27.

type preset struct {
	imap, smtp string
	smtpPort   int
	localUser  bool   // inloggningsnamnet är adressen utan domän
	note       string // det medlemmen behöver veta
}

var presets = map[string]preset{
	"gmail.com":    {"imap.gmail.com", "smtp.gmail.com", 465, false, "Gmail kräver tvåstegsverifiering och ett applösenord. Det vanliga lösenordet fungerar inte."},
	"icloud.com":   {"imap.mail.me.com", "smtp.mail.me.com", 587, false, "iCloud kräver ett appspecifikt lösenord från ditt Apple-konto."},
	"fastmail.com": {"imap.fastmail.com", "smtp.fastmail.com", 465, false, "Fastmail kräver ett applösenord. Det går inte med Basic-abonnemanget."},
	"yahoo.com":    {"imap.mail.yahoo.com", "smtp.mail.yahoo.com", 465, false, "Yahoo kräver ett applösenord."},
}

func init() {
	presets["googlemail.com"] = presets["gmail.com"]
	presets["me.com"] = presets["icloud.com"]
	presets["mac.com"] = presets["icloud.com"]
	presets["fastmail.fm"] = presets["fastmail.com"]
}

// Leverantörer som inte går att använda: de kräver inloggning i en
// webbläsare (OAuth) eller ett eget program på datorn.
var unsupported = map[string]string{
	"outlook.com":    "Outlook.com kräver inloggning via webbläsare (OAuth) och går inte att koppla med applösenord.",
	"hotmail.com":    "Hotmail kräver inloggning via webbläsare (OAuth) och går inte att koppla med applösenord.",
	"live.com":       "Live kräver inloggning via webbläsare (OAuth) och går inte att koppla med applösenord.",
	"live.se":        "Live kräver inloggning via webbläsare (OAuth) och går inte att koppla med applösenord.",
	"hotmail.se":     "Hotmail kräver inloggning via webbläsare (OAuth) och går inte att koppla med applösenord.",
	"proton.me":      "Proton Mail går bara att nå genom programmet Bridge på din egen dator, inte härifrån.",
	"protonmail.com": "Proton Mail går bara att nå genom programmet Bridge på din egen dator, inte härifrån.",
}

// Guess fyller i serveruppgifterna för en känd leverantör. known är
// falskt när medlemmen får skriva in dem själv. refuse är en förklaring
// när leverantören inte går att använda alls.
func Guess(address string) (a Account, note string, known bool, refuse string) {
	address = strings.TrimSpace(address)
	a = Account{Address: address, Username: address, IMAPPort: 993, SMTPPort: 465}
	_, domain, _ := strings.Cut(strings.ToLower(address), "@")
	if why, no := unsupported[domain]; no {
		return a, "", false, why
	}
	p, ok := presets[domain]
	if !ok {
		return a, "", false, ""
	}
	a.IMAPHost, a.SMTPHost, a.SMTPPort = p.imap, p.smtp, p.smtpPort
	return a, p.note, true, ""
}
