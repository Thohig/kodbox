package sshd

import (
	"fmt"
	"testing"
)

// TestTour går igenom skärmarna i en vanlig terminal och i en smal
// mobilterminal. Kör med -v för att se hur de ser ut.
func TestTour(t *testing.T) {
	for _, size := range []struct{ cols, rows int }{{80, 24}, {38, 20}} {
		t.Run(fmt.Sprintf("%dx%d", size.cols, size.rows), func(t *testing.T) {
			b := startBBS(t, nil)
			åsa, åsaKey := b.member("Åsa")
			bo, _ := b.member("Bo")
			chans, _ := b.core.Channels(åsa.ID)
			b.core.Post(bo.ID, chans[0].ID, "Hej Åsa! Är du där?")
			b.core.Post(b.sysop.ID, chans[0].ID, "Välkomna till Kodbox, allihop. Här pratar vi om allt möjligt.")

			guest := b.dial("x", newSigner(t), size.cols, size.rows)
			guest.expect("Kod:")
			guest.show("Kodskärmen")

			tm := b.dial("x", åsaKey, size.cols, size.rows)
			tm.expect("Sedan sist")
			tm.expect("Lägg på")
			tm.show("Välkomstskärmen")

			tm.press("v")
			tm.expect("inne just nu")
			tm.show("Vilka är inne")
			tm.press("\x1b")
			tm.expect("Sedan sist")
		})
	}
}
