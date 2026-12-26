package sshd

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

var codePattern = regexp.MustCompile(`[0-9A-Z]{5}(-[0-9A-Z]{5}){3}`)

// sysopTerm ringer upp som en sysop med egen nyckel.
func (b *bbs) sysopTerm(name string) *term {
	b.t.Helper()
	key := newSigner(b.t)
	if _, err := b.core.CreateSysop(name, key.PublicKey()); err != nil {
		b.t.Fatal(err)
	}
	tm := b.dial("x", key, 80, 24)
	tm.expect("[S] Sysop")
	return tm
}

func TestMemberHasNoSysopMenu(t *testing.T) {
	b := startBBS(t, nil)
	_, key := b.member("Åsa")
	tm := b.dial("x", key, 80, 24)
	tm.expect("Lägg på")
	if strings.Contains(tm.text(), "Sysop") {
		t.Fatal("medlemmen ser sysop-menyn")
	}
	tm.press("s")
	time.Sleep(100 * time.Millisecond)
	tm.expect("KODBOX · Huvudmeny") // tangenten gör ingenting
}

func TestSysopInvitesSomeone(t *testing.T) {
	b := startBBS(t, nil)
	vera := b.sysopTerm("Vera")
	vera.press("s")
	vera.expect("Skapa inbjudningskod")
	vera.press("i")
	vera.expect("Inbjudningskod:")
	vera.expect("(1 oanvända)")
	code := codePattern.FindString(vera.text())
	if code == "" {
		t.Fatalf("ingen kod på skärmen:\n%s", vera.text())
	}

	// Den inbjudna ringer upp med koden.
	guest := b.dial("x", newSigner(t), 80, 24)
	guest.expect("Kod:")
	guest.typeLine(code)
	guest.expect("Namn:")
	guest.typeLine("Örjan")
	guest.expect("Välkommen, Örjan!")

	// Loggen visar vad som hänt, nyast först.
	vera.press("g")
	vera.expect("Örjan registrerade sig")
	vera.expect("Vera skapade inbjudningskod")
}

func TestSysopDisablesAndEnablesAccount(t *testing.T) {
	b := startBBS(t, nil)
	_, åsaKey := b.member("Åsa")
	åsa := b.dial("x", åsaKey, 80, 24)
	åsa.expect("Lägg på")

	vera := b.sysopTerm("Vera")
	vera.press("s")
	vera.expect("Konton")
	vera.press("k")
	vera.expect("3 konton")
	vera.expect("› Sysop") // namnordning: Sysop, Vera, Åsa
	vera.press("\x1b[B")   // pil ner
	vera.press("\x1b[B")
	vera.expect("› Åsa")
	vera.press("\r")
	vera.expect("Stänga av Åsa?")
	vera.press("j")
	vera.expect("Åsa är avstängd och utkastad.")
	vera.expect("medlem  avstängd")

	åsa.expect("kontot är avstängt")
	åsa.expectHangUp()

	// Sig själv kan man inte stänga av.
	vera.press("\x1b[A") // pil upp
	vera.expect("› Vera")
	vera.press("\r")
	vera.expect("du kan inte stänga av dig själv")

	// Öppna Åsa igen.
	vera.press("\x1b[B")
	vera.expect("› Åsa")
	vera.press("\r")
	vera.expect("Åsa är öppnad igen.")
	åsa = b.dial("x", åsaKey, 80, 24)
	åsa.expect("Välkommen, Åsa!")

	vera.press("\x1b")
	vera.expect("Skapa inbjudningskod")
	vera.press("g")
	vera.expect("Vera öppnade Åsa")
	vera.expect("Vera stängde av Åsa")
}

func TestSysopCreatesChannel(t *testing.T) {
	b := startBBS(t, nil)
	vera := b.sysopTerm("Vera")
	vera.press("s")
	vera.expect("Ny kanal")
	vera.press("n")
	vera.expect("Kanalens namn:")
	vera.typeLine("två ord")
	vera.expect("namnet ska vara")
	vera.typeLine("Köket")
	vera.expect("Beskrivning")
	vera.typeLine("Mat och fika")
	vera.expect("Kanalen #köket är skapad.")

	vera.press("\x1b")
	vera.expect("KODBOX · Huvudmeny")
	vera.press("c")
	vera.expect("#köket")
}

func TestMyKeys(t *testing.T) {
	b := startBBS(t, nil)
	åsa, phoneKey := b.member("Åsa")

	phone := b.dial("x", phoneKey, 80, 24)
	phone.expect("Lägg på")
	phone.press("n")
	phone.expect("(den här)")
	phone.press("t")
	phone.expect("sista nyckel kan inte tas bort")
	phone.press("n")
	phone.expect("Nyckelkod:")
	code := codePattern.FindString(phone.text())

	// Den nya enheten lägger till sin nyckel med koden.
	laptopKey := newSigner(t)
	laptop := b.dial("x", laptopKey, 80, 24)
	laptop.expect("Kod:")
	laptop.typeLine(code)
	laptop.expect("Välkommen, Åsa!")

	// Från laptopen tas mobilens nyckel bort. Mobilens session bryts.
	laptop.press("n")
	laptop.expect("(den här)")
	laptop.press("t") // den första nyckeln (mobilens) är vald
	laptop.expect("Ta bort nyckeln?")
	laptop.press("j")
	phone.expect("nyckeln är borttagen")
	phone.expectHangUp()

	keys, _ := b.core.Keys(åsa.ID)
	if len(keys) != 1 {
		t.Fatalf("%d nycklar kvar, vill ha 1", len(keys))
	}
	// Den borttagna nyckeln är en okänd nyckel igen.
	again := b.dial("x", phoneKey, 80, 24)
	again.expect("Kod:")
}
