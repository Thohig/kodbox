// Package relay delar Kodbox i två program, så att det ena kan uppdateras
// utan att någon tappar linjen.
//
// Växeln (Gateway) håller SSH-anslutningarna. Den gör så lite som möjligt:
// allt användaren skriver skickas vidare till programmet bakom, och allt
// programmet ritar skickas tillbaka. Programmet bakom (Backend) är hela
// Kodbox: konton, chatt och gränssnitt.
//
// När programmet bakom startas om står växeln kvar med linjerna, ber
// användarna vänta ett ögonblick och kopplar in dem i den nya versionen.
// De hamnar i huvudmenyn igen, men behöver inte ringa upp på nytt.
//
// Växeln och programmet pratar över en unix-socket som bara Kodbox egen
// användare kommer åt. Varje SSH-session har en egen anslutning dit.
package relay

import (
	"encoding/binary"
	"errors"
	"io"
)

// Varje meddelande på socketen är en ram: ett tecken som säger vad det
// är, fyra byte längd och sedan innehållet.
const (
	frameHello   = 'h' // växeln → programmet: vem som ringer (JSON, först av allt)
	frameData    = 'd' // åt båda håll: tangenttryckningar respektive skärmtext
	frameWindow  = 'w' // växeln → programmet: ny fönsterstorlek (JSON)
	frameExit    = 'x' // programmet → växeln: sessionen är slut, lägg på
	frameRestart = 'r' // programmet → växeln: jag startas om, håll linjen (innehåll: platsen i programmet)

	// Bara för git och sftp, där det inte finns någon terminal utan
	// strömmar:
	frameErr = 'e' // programmet → växeln: text till klientens stderr
	frameEOF = 'c' // växeln → programmet: klienten har skickat klart

	maxFrame = 64 * 1024
)

// hello beskriver den som ringer. Växeln har redan kontrollerat att
// klienten äger nyckeln; programmet litar på det.
type hello struct {
	Key    string   `json:"key"`    // publik nyckel i authorized_keys-format
	Client string   `json:"client"` // det gränser räknas per (IP-adress eller nät)
	Env    []string `json:"env"`
	Width  int      `json:"width"`
	Height int      `json:"height"`

	// Resume är platsen i programmet som det förra programmet uppgav
	// när det stängdes. Växeln bär den bara vidare, utan att tolka den.
	Resume []byte `json:"resume,omitempty"`

	// Git är satt när det som ringer är en git-klient och inte en
	// terminal.
	Git *gitHello `json:"git,omitempty"`

	// SFTP är satt när det som ringer är en sftp-klient som vill till
	// filarkivet.
	SFTP bool `json:"sftp,omitempty"`
}

type gitHello struct {
	Service string `json:"service"`
	Project string `json:"project"`
}

type window struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// writeFrame skriver ramen med ett enda Write-anrop, så att ramar från
// olika håll inte kan blandas ihop.
func writeFrame(w io.Writer, kind byte, payload []byte) error {
	if len(payload) > maxFrame {
		return errors.New("för stor ram")
	}
	buf := make([]byte, 5+len(payload))
	buf[0] = kind
	binary.BigEndian.PutUint32(buf[1:], uint32(len(payload)))
	copy(buf[5:], payload)
	_, err := w.Write(buf)
	return err
}

func readFrame(r io.Reader) (kind byte, payload []byte, err error) {
	var header [5]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(header[1:])
	if size > maxFrame {
		return 0, nil, errors.New("för stor ram")
	}
	payload = make([]byte, size)
	_, err = io.ReadFull(r, payload)
	return header[0], payload, err
}
