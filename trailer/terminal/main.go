// terminal ringer upp Kodbox med ssh och skriver ner skärmen varje gång den
// ändras, för trailern (trailer/README.md). Tangenterna läses från stdin,
// en JSON-sträng per rad. Varje bild är en rad JSON på stdout: tiden, var
// markören står och skärmens rader som bitar av [text, färg, fetstil].
//
//	terminal <adress> <nyckelfil>
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"io"
	"log"
	"os"
	"sync"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/crypto/ssh"
)

const cols, rows = 80, 24

func main() {
	pem, err := os.ReadFile(os.Args[2])
	check(err)
	key, err := ssh.ParsePrivateKey(pem)
	check(err)
	conn, err := ssh.Dial("tcp", os.Args[1], &ssh.ClientConfig{User: "trailer", Auth: []ssh.AuthMethod{ssh.PublicKeys(key)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second}) // bara den egna datorn
	check(err)
	s, err := conn.NewSession()
	check(err)
	in, _ := s.StdinPipe()
	out, _ := s.StdoutPipe()
	check(s.RequestPty("xterm-256color", rows, cols, ssh.TerminalModes{}))
	check(s.Shell())

	var mu sync.Mutex
	emu := cvt.NewEmulator(cols, rows)
	go io.Copy(in, emu) // terminalens svar på programmets frågor
	go func() {
		keys := bufio.NewScanner(os.Stdin)
		for keys.Scan() {
			var k string
			if json.Unmarshal(keys.Bytes(), &k) == nil {
				io.WriteString(in, k)
			}
		}
		conn.Close()
	}()
	go func() {
		w := bufio.NewWriter(os.Stdout)
		var last []byte
		for range time.Tick(33 * time.Millisecond) {
			mu.Lock()
			screen := snapshot(emu)
			mu.Unlock()
			if b, _ := json.Marshal(screen); !bytes.Equal(b, last) {
				last = b
				fmt.Fprintf(w, `{"ms":%d,"rader":%s}`+"\n", time.Now().UnixMilli(), b)
				w.Flush()
			}
		}
	}()
	buf := make([]byte, 32*1024)
	for {
		n, err := out.Read(buf)
		mu.Lock()
		emu.Write(buf[:n])
		mu.Unlock()
		if err != nil {
			return
		}
	}
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// snapshot är skärmen som rader av [text, färgnummer eller -1, fetstil].
func snapshot(emu *cvt.Emulator) [][][3]any {
	screen := make([][][3]any, rows)
	for y := range screen {
		screen[y] = [][3]any{}
		for x := 0; x < cols; x++ {
			text, fg, bold := " ", -1, 0
			if c := emu.CellAt(x, y); c != nil {
				if c.Width == 0 {
					continue
				}
				if c.Content != "" {
					text = c.Content
				}
				fg = number(c.Style.Fg)
				bold = int(c.Style.Attrs & 1)
			}
			row := screen[y]
			if n := len(row); n > 0 && row[n-1][1] == fg && row[n-1][2] == bold {
				row[n-1][0] = row[n-1][0].(string) + text
			} else {
				screen[y] = append(row, [3]any{text, fg, bold})
			}
		}
	}
	return screen
}

func number(c color.Color) int {
	switch c := c.(type) {
	case ansi.BasicColor:
		return int(c)
	case ansi.IndexedColor:
		return int(c)
	}
	return -1
}
