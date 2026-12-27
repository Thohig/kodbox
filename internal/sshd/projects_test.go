package sshd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kodbox/internal/core"
)

// pushSample lägger ett litet Go-program i projektets arkiv, direkt på
// disken, och antecknar det som en push från kontot.
func (b *bbs) pushSample(t *testing.T, p core.Project, by core.Account) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, content string) {
		full := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "# Hej\n\nEtt litet exempel.\n")
	write("cmd/hej/main.go", "package main\n\nimport \"fmt\"\n\n// main hälsar.\nfunc main() {\n\tfmt.Println(\"Hej, världen!\")\n}\n")
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME="+by.Name, "GIT_AUTHOR_EMAIL=test@example.org",
			"GIT_COMMITTER_NAME="+by.Name, "GIT_COMMITTER_EMAIL=test@example.org", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-q", "-m", "Första versionen")
	git("push", "-q", b.repos.Path(p.ID), "main")
	if _, err := b.core.RecordPush(by.ID, p.ID, "main", 1, "Första versionen"); err != nil {
		t.Fatal(err)
	}
}

func TestProjects(t *testing.T) {
	for _, size := range []struct{ cols, rows int }{{80, 24}, {38, 20}} {
		t.Run(fmt.Sprintf("%dx%d", size.cols, size.rows), func(t *testing.T) {
			b := startBBS(t, nil)
			bo, boKey := b.member("Bo")
			cia, ciaKey := b.member("Cia")
			dan, danKey := b.member("Dan")

			tm := b.dial("x", boKey, size.cols, size.rows)
			tm.expect("[P] Projekt")
			tm.press("p")
			tm.expect("inte med i något projekt")
			tm.press("n")
			tm.expect("Projektets namn:")
			tm.typeLine("Fel Namn")
			tm.expect("Projektets namn:")
			tm.typeLine("hej")
			tm.expect("Beskrivning")
			tm.typeLine("Ett exempel")
			tm.expect("Arkivet är tomt")
			tm.expect("[F] Filer")
			tm.show("Tomt projekt")

			p, err := b.core.ProjectByName(bo.ID, "hej")
			if err != nil {
				t.Fatal(err)
			}

			// Lägg till Cia med läsrätt.
			tm.press("m")
			tm.expect("Bo")
			tm.press("a")
			tm.expect("Kontots namn:")
			tm.typeLine("cia")
			tm.expect("[L] läsa")
			tm.press("l")
			tm.expect("Cia är nu med")
			tm.show("Medlemmar")
			tm.press("\x1b")
			tm.expect("[F] Filer")

			// Cia ser en push på sin huvudmeny, Dan ser ingenting.
			ciaTerm := b.dial("x", ciaKey, size.cols, size.rows)
			ciaTerm.expect("Sedan sist")
			danTerm := b.dial("x", danKey, size.cols, size.rows)
			danTerm.expect("Sedan sist")
			b.pushSample(t, p, bo)
			ciaTerm.expect("1 ny händelse i koden")
			ciaTerm.show("Sedan sist med kod")
			danTerm.never("hej")
			danTerm.press("p")
			danTerm.expect("inte med i något projekt")
			if _, err := b.core.Project(dan.ID, p.ID); err == nil {
				t.Fatal("Dan kom åt ett projekt han inte är med i")
			}

			// Bo bläddrar i filerna.
			tm.expect("git clone")
			tm.expect("Bo skickade 1 commit")
			tm.show("Projekt med kod")
			tm.press("f")
			tm.expect("cmd/")
			tm.expect("README.md")
			tm.show("Filer")
			tm.press("\r")
			tm.expect("hej/")
			tm.press("\r")
			tm.expect("main.go")
			tm.press("\r")
			tm.expect("func main()")
			tm.expect("världen!")
			tm.show("En fil")
			tm.press("\x1b")
			tm.expectGone("func main()")
			tm.expect("› main.go")
			tm.press("\x1b")
			tm.expect("› hej/")
			tm.press("\x1b")
			tm.expect("› cmd/")
			tm.press("\x1b")
			tm.expect("[H] Historik")

			tm.press("h")
			tm.expect("Första versionen")
			tm.show("Historik")
			tm.press("\r")
			tm.expect("commit ")
			tm.expect("+# Hej")
			tm.show("En commit")
			tm.press("\x1b")
			tm.expect("gren main")
			tm.press("\x1b")
			tm.expect("[K] Kanalen #hej")

			// Projektets kanal syns för medlemmar men inte för Dan.
			tm.press("k")
			tm.expect("Chatt #hej")
			tm.typeLine("Bara för oss")
			tm.expect("Bo: Bara för oss")
			chans, _ := b.core.Channels(dan.ID)
			for _, ch := range chans {
				if ch.Name == "hej" {
					t.Fatal("Dan ser projektets kanal")
				}
			}

			// Cia har bara läsrätt.
			if _, err := b.core.RecordPush(cia.ID, p.ID, "main", 1, "x"); err != core.ErrReadOnly {
				t.Fatalf("Cia med läsrätt: %v", err)
			}
		})
	}
}

func TestSysopFeaturesAndProjects(t *testing.T) {
	b := startBBS(t, nil)
	key := newSigner(t)
	b.core.CreateSysop("Åsa", key.PublicKey())
	bo, boKey := b.member("Bo")
	p, err := b.core.CreateProject(bo.ID, "hemligt", "")
	if err != nil {
		t.Fatal(err)
	}
	b.pushSample(t, p, bo)

	boTerm := b.dial("x", boKey, 80, 24)
	boTerm.expect("[P] Projekt")

	tm := b.dial("x", key, 80, 24)
	tm.expect("[S] Sysop")
	tm.press("s")
	tm.expect("[G] Logg")
	tm.press("k")
	tm.expect("konton")
	accounts, _ := b.core.Accounts(b.sysop.ID)
	for i, a := range accounts {
		if a.ID == bo.ID {
			tm.press(strings.Repeat("\x1b[B", i))
		}
	}
	tm.press("f")
	tm.expect("Funktioner för Bo")
	pad := func(s string) string { return fmt.Sprintf("%-24s", s) }
	for _, want := range []string{pad("Projekt") + "på", pad("GitHub") + "av", pad("E-post") + "av"} {
		tm.expect(want)
	}
	tm.show("Funktioner")
	tm.press("\r")
	tm.expect("Projekt är avstängt för Bo")

	// Bo förlorar menyvalet direkt, och core nekar även utan menyn.
	boTerm.expectGone("[P] Projekt")
	if _, err := b.core.Projects(bo.ID); err != core.ErrFeatureOff {
		t.Fatalf("Bo utan funktionen: %v", err)
	}
	tm.press("\r")
	tm.expect("Projekt är påslaget för Bo")
	boTerm.expect("[P] Projekt")

	// Sysop ser att projektet finns men kan inte läsa det.
	tm.press("\x1b")
	tm.expect("konton")
	tm.press("\x1b")
	tm.expect("[G] Logg")
	tm.press("p")
	tm.expect("1 projekt")
	tm.expect("hemligt")
	tm.show("Sysop: projekt")
	if _, err := b.core.Project(b.sysop.ID, p.ID); err == nil {
		t.Fatal("sysop kan läsa ett projekt utan att vara med")
	}
	tm.press("t")
	tm.expect("[J/N]")
	tm.press("j")
	tm.expect("Projektet hemligt är borttaget")
	if _, err := os.Stat(b.repos.Path(p.ID)); !os.IsNotExist(err) {
		t.Fatal("arkivet ligger kvar på disken")
	}
}

func TestMenuBoxes(t *testing.T) {
	b := startBBS(t, nil)
	_, key := b.member("Bo")
	tm := b.dial("x", key, 80, 24)
	for _, want := range []string{"Servern", "OS ", "CPU ", "Minne", "Disk ", "ledigt", "Nytt i Kodbox", "Vandra ihop i chatten"} {
		tm.expect(want)
	}
	tm.never("…") // inget i rutorna är kapat
	tm.press("i")
	tm.expect("Igång")
	tm.press("\x1b[6~\x1b[6~\x1b[6~")
	tm.expect("Hitta i projektet")
	tm.show("Info")
	tm.press("\x1b")
	tm.expect("Sedan sist")

	// I en smal terminal ryms inte rutorna, men Info har samma uppgifter.
	narrow := b.dial("x", key, 38, 20)
	narrow.expect("[I] Info")
	narrow.never("Nytt i Kodbox")
	narrow.press("i")
	narrow.expect("Disk ")
	narrow.expect("Nytt i Kodbox")
	narrow.show("Info, smalt")
}
