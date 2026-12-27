package sshd

import (
	"bufio"
	"context"
	"fmt"
	"strings"
	"testing"

	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/door"
)

// echoDoor är en liten door för testerna: den hälsar, skriver tillbaka
// det man skriver med stora bokstäver och stängs med q.
type echoDoor struct{}

func (echoDoor) Run(ctx context.Context, who door.Caller, t door.Terminal) error {
	fmt.Fprintf(t.Out, "EKODÖRREN %dx%d, hej %s\r\n", t.Size.Width, t.Size.Height, who.Name)
	in := bufio.NewReader(t.In)
	for {
		r, _, err := in.ReadRune()
		if err != nil {
			return ctx.Err()
		}
		switch r {
		case 'q':
			return nil
		case '!':
			panic("aj")
		}
		fmt.Fprint(t.Out, strings.ToUpper(string(r)))
	}
}

func withEcho(t *testing.T, b *bbs) {
	t.Helper()
	if err := b.doors.Add(door.Door{Key: "eko", Title: "Ekodörren", Description: "Säger det du säger", Program: echoDoor{}}); err != nil {
		t.Fatal(err)
	}
}

func TestNoDoorsNoMenu(t *testing.T) {
	b := startBBS(t, nil)
	_, key := b.member("Bo")
	tm := b.dial("x", key, 80, 24)
	tm.expect("[L] Lägg på")
	tm.never("Doors")
}

func TestDoor(t *testing.T) {
	for _, size := range []struct{ cols, rows int }{{80, 24}, {38, 20}} {
		t.Run(fmt.Sprintf("%dx%d", size.cols, size.rows), func(t *testing.T) {
			b := startBBS(t, func(l *config.Limits) { l.ChatMessages = 1000 })
			withEcho(t, b)
			bo, boKey := b.member("Bo")
			cia, _ := b.member("Cia")
			tm := b.dial("x", boKey, size.cols, size.rows)
			tm.expect("[D] Doors")
			tm.press("d")
			tm.expect("› Ekodörren")
			tm.show("Doors")
			tm.press("\r")
			tm.expect(fmt.Sprintf("EKODÖRREN %dx%d, hej Bo", size.cols, size.rows))

			// Första tangenten går till dörren, inte till Kodbox.
			tm.press("a")
			tm.expect("A")
			tm.press("bcå")
			tm.expect("ABCÅ")

			// Chatten går vidare utan att sessionen bakom dörren blir efter.
			channels, _ := b.core.Channels(cia.ID)
			for i := 0; i < 400; i++ {
				if _, err := b.core.Post(cia.ID, channels[0].ID, fmt.Sprintf("rad %d", i)); err != nil {
					t.Fatal(err)
				}
			}
			tm.press("d")
			tm.expect("ABCÅD")

			tm.press("q")
			tm.expect("Välkommen tillbaka.")
			tm.expect("› Ekodörren")

			// Tillbaka i Kodbox fungerar allt som förut.
			tm.press("\x1b")
			tm.expect("[C] Chatt")
			tm.press("c")
			tm.expect("Tab kanal")
			tm.expect("rad 399")
			tm.press("\x1b")
			tm.expect("[D] Doors")

			// En door som kraschar tar inte med sig sessionen.
			tm.press("d")
			tm.expect("› Ekodörren")
			tm.press("\r")
			tm.expect("EKODÖRREN")
			tm.press("!")
			tm.expect("Dörren stängdes med ett fel")

			// Sysop slår av funktionen: det gäller direkt, inte bara i menyn.
			if err := b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureDoors, false); err != nil {
				t.Fatal(err)
			}
			tm.press("\r")
			tm.expect("inte påslagen")
			tm.never("EKODÖRREN")
			tm.press("\x1b")
			tm.expect("[C] Chatt")
			tm.never("[D] Doors")
		})
	}
}

func TestDoorClosesWhenAccountIsDisabled(t *testing.T) {
	b := startBBS(t, nil)
	withEcho(t, b)
	bo, key := b.member("Bo")
	tm := b.dial("x", key, 80, 24)
	tm.expect("[D] Doors")
	tm.press("d")
	tm.expect("› Ekodörren")
	tm.press("\r")
	tm.expect("EKODÖRREN")
	if err := b.core.DisableAccount(b.sysop.ID, bo.ID, "test"); err != nil {
		t.Fatal(err)
	}
	tm.expectHangUp()
}

func TestDoorAndRestart(t *testing.T) {
	b := startSplitBBS(t, nil)
	withEcho(t, b)
	_, key := b.member("Bo")
	tm := b.dial("x", key, 80, 24)
	tm.expect("[D] Doors")
	tm.press("d")
	tm.expect("› Ekodörren")
	tm.press("\r")
	tm.expect("EKODÖRREN")
	b.stopBackend()
	tm.expect("Kodbox uppdateras")
	b.startBackend()
	tm.expect("› Ekodörren") // tillbaka i listan, linjen höll
	tm.press("\r")
	tm.expect("EKODÖRREN")
	tm.press("xq")
	tm.expect("Välkommen tillbaka.")
}
