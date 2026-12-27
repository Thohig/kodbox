package sshd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kodbox/internal/core"
)

// TestRunButton kör projektets kommando i en engångscontainer och ser
// resultatet på skärmen Provkör och i projektets kanal.
func TestRunButton(t *testing.T) {
	b, dir := boxBBS(t, 1)
	bo, boKey := b.member("Bo")
	cia, ciaKey := b.member("Cia")
	dan, danKey := b.member("Dan")
	p, err := b.core.CreateProject(bo.ID, "hej", "")
	if err != nil {
		t.Fatal(err)
	}
	b.pushSample(t, p, bo)
	b.core.AddProjectMember(bo.ID, p.ID, "Cia", core.ProjectWrite)
	b.core.AddProjectMember(bo.ID, p.ID, "Dan", core.ProjectRead)
	for _, a := range []core.Account{bo, cia, dan} {
		b.core.SetFeature(b.sysop.ID, a.ID, core.FeatureRun, true)
	}
	open := func(tm *term) {
		tm.expect("[P] Projekt")
		tm.press("p")
		tm.expect("Enter öppna")
		tm.press("\r")
		tm.expect("[P] Provkör")
		tm.press("p")
		tm.expect("Körs i en ny container utan nät")
	}

	// Ägaren sätter kommandot.
	tm := b.dial("x", boKey, 80, 24)
	open(tm)
	tm.expect("Projektet har inget kör-kommando än. Tryck C")
	tm.expect("Inga körningar än.")
	tm.press("k")
	tm.expect("Projektet har inget kör-kommando")
	tm.press("c")
	tm.expect("Kommandot körs med sh i /work")
	tm.typeLine("cat README.md; echo klart; exit 3")
	tm.expect("Kommandot är sparat.")
	tm.expect("Kommando: cat README.md; echo klart; exit 3")

	// Cia har skrivrätt: hon kör, men får inte ändra kommandot.
	ct := b.dial("x", ciaKey, 80, 24)
	open(ct)
	ct.never("C kommando")
	ct.press("c")
	ct.never("Kommandot körs med sh")
	ct.press("k")
	ct.expect("✗ slutkod 3")
	ct.show("Provkör")
	ct.press("\r")
	ct.expect("Cia körde cat README.md")
	ct.expect("# Hej")
	ct.expect("klart")
	ct.show("En körning")

	// Bo ser den också, utan att göra något, och raden i kanalen.
	tm.expect("✗ slutkod 3")
	tm.press("\x1b")
	tm.expect("[P] Provkör  cat README.md")
	tm.press("k")
	tm.expect("▶ körde cat README.md; echo klart; exit 3 på main@")
	tm.expect("Ett litet exempel.")
	tm.expect("klart")
	tm.show("Kanalen")

	// Containern var en engångscontainer med samma gränser, och är borta.
	log, _ := os.ReadFile(filepath.Join(dir, "log"))
	for _, want := range []string{"run --rm --interactive", "--name kodbox-once-p", "--network none", "--read-only", "--cap-drop all",
		"--memory 512m", "--pids-limit 128", "--timeout 60", "--pull never"} {
		if !strings.Contains(string(log), want) {
			t.Fatalf("körningen startades utan %q:\n%s", want, log)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "c")); len(entries) != 0 {
		t.Fatalf("containern finns kvar: %v", entries)
	}

	// En körning som går bra.
	if err := b.core.SetRunCommand(bo.ID, p.ID, "ls cmd/hej"); err != nil {
		t.Fatal(err)
	}
	ct.press("\x1b")
	ct.expect("Kommando: ls cmd/hej")
	ct.press("k")
	ct.expect("✓ klart")
	tm.expect("main.go")

	// Dan har läsrätt: han ser körningarna men kan inte starta någon.
	dt := b.dial("x", danKey, 38, 20)
	open(dt)
	dt.expect("✓ klart")
	dt.never("K kör")
	dt.show("Provkör, smalt")
	dt.press("k")
	dt.expect("Du har bara läsrätt i projektet.")
	if list, _ := b.core.Runs(dan.ID, p.ID, 10); len(list) != 2 {
		t.Fatalf("körningar = %d", len(list))
	}
}
