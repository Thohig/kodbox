package sshd

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"kodbox/internal/core"
	"kodbox/internal/repo"
)

func changeFor(path, content, base string) repo.Change {
	return repo.Change{Branch: "main", Path: path, Content: content, Base: base,
		Author: "Dan", Email: "dan@kodbox", Message: "En push\n", When: time.Now()}
}

// inEditor ger Bo (ägare) och Cia (skrivrätt) med samma fil öppen.
func inEditor(t *testing.T, b *bbs, cols, rows int) (p core.Project, bo, cia *term, boAcc, ciaAcc core.Account) {
	t.Helper()
	boAcc, boKey := b.member("Bo")
	ciaAcc, ciaKey := b.member("Cia")
	p, err := b.core.CreateProject(boAcc.ID, "hej", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.core.AddProjectMember(boAcc.ID, p.ID, "Cia", core.ProjectWrite); err != nil {
		t.Fatal(err)
	}
	b.pushSample(t, p, boAcc)
	bo = b.dial("x", boKey, cols, rows)
	cia = b.dial("x", ciaKey, cols, rows)
	for _, tm := range []*term{bo, cia} {
		tm.expect("[P] Projekt")
		tm.press("p")
		tm.expect("Enter öppna")
		tm.press("\r")
		tm.expect("[F] Filer")
		tm.press("f")
		tm.expect("README.md")
		tm.press("\x1b[B") // README.md, efter mappen cmd/
		tm.expect("› README.md")
		tm.press("e")
		tm.expect("Ett litet exempel.")
		tm.expect("sparat")
	}
	return p, bo, cia, boAcc, ciaAcc
}

func TestEditTogether(t *testing.T) {
	for _, size := range []struct{ cols, rows int }{{80, 24}, {38, 20}} {
		t.Run(fmt.Sprintf("%dx%d", size.cols, size.rows), func(t *testing.T) {
			b := startBBS(t, nil)
			p, bo, cia, _, _ := inEditor(t, b, size.cols, size.rows)

			// Bo skriver en ny första rad. Cia ser den medan han skriver.
			bo.press("Hej från Bo åäö")
			cia.expect("Hej från Bo åäö# Hej")
			cia.expect("osparat")
			cia.expect(" Bo ")
			bo.press("\r")
			cia.expect("2 # Hej")

			// Cia skriver samtidigt, sist i filen.
			cia.press("\x1b[1;5F") // Ctrl+End
			cia.press("Och från Cia")
			bo.expect("Och från Cia")
			bo.expect(" Cia ")
			bo.expect("r5")
			bo.show("Två i editorn")

			// Bo sparar. Båda ser att det är sparat, och Cia står som medförfattare.
			bo.press("\x13") // Ctrl+S
			bo.expect("Vad har ändrats?")
			bo.press("\r")
			bo.expect("Sparat som commit")
			cia.expectGone("osparat")
			log, err := b.repos.Log(p.ID, "main", 0, 5)
			if err != nil || len(log) != 2 {
				t.Fatalf("historik: %+v, %v", log, err)
			}
			if log[0].Subject != "Ändrade README.md" || log[0].Author != "Bo" || !strings.Contains(log[0].Message, "Co-authored-by: Cia <cia@kodbox>") {
				t.Fatalf("commiten: %+v", log[0])
			}
			file, _ := b.repos.File(p.ID, "main", "README.md")
			if file.Text != "Hej från Bo åäö\n# Hej\n\nEtt litet exempel.\nOch från Cia\n" {
				t.Fatalf("filen: %q", file.Text)
			}
			if out, err := exec.Command("git", "-C", b.repos.Path(p.ID), "fsck", "--strict").CombinedOutput(); err != nil {
				t.Fatalf("git fsck: %v\n%s", err, out)
			}

			// Ändringen syns i Sedan sist för den andra.
			cia.press("\x1b")
			cia.expect("› README.md")
			cia.press("\x1b")
			cia.expect("sparade i main")
		})
	}
}

func TestEditorDraftsAndNewFile(t *testing.T) {
	b := startBBS(t, nil)
	bo, boKey := b.member("Bo")
	p, err := b.core.CreateProject(bo.ID, "nytt", "")
	if err != nil {
		t.Fatal(err)
	}
	tm := b.dial("x", boKey, 80, 24)
	tm.expect("[P] Projekt")
	tm.press("p")
	tm.expect("Enter öppna")
	tm.press("\r")
	tm.expect("[F] Filer")
	tm.press("f")
	tm.expect("Arkivet är tomt. Tryck N")

	// Första filen i ett tomt arkiv, i en undermapp.
	tm.press("n")
	tm.expect("Ny fil:")
	tm.typeLine("../utanför")
	tm.expect("Det går inte att ha en fil som heter så")
	tm.press("n")
	tm.expect("Ny fil:")
	tm.typeLine("cmd/hej/main.go")
	tm.expect("nytt · cmd/hej/main.go")
	tm.press("package main\r\rfunc main() {\r\tprintln(\"hej\")\r")
	tm.expect("println")
	tm.show("Ny fil")

	// Lämnar utan att spara: utkastet finns kvar och syns i fillistan.
	tm.press("\x1b")
	tm.expect("osparat i editorn")
	tm.expect("nytt · cmd/hej")
	if branches, _ := b.repos.Branches(p.ID); len(branches) != 0 {
		t.Fatal("något sparades utan att någon bad om det")
	}
	tm.show("Utkast i fillistan")
	tm.press("\r")
	tm.expect("Här finns osparade ändringar")
	tm.expect("println")

	// Raden efter println fick samma indrag. Avsluta funktionen och spara.
	tm.press("\x1b[1;5F") // Ctrl+End
	tm.expect("kol 2")
	tm.press("\x7f}")
	tm.press("\x13")
	tm.expect("Lade till main.go")
	tm.press("\r")
	tm.expect("Sparat som commit")
	file, err := b.repos.File(p.ID, "main", "cmd/hej/main.go")
	if err != nil || file.Text != "package main\n\nfunc main() {\n\tprintln(\"hej\")\n}\n" {
		t.Fatalf("filen: %q, %v", file.Text, err)
	}
	tm.press("\x1b")
	tm.expect("› main.go")
	tm.never("osparat i editorn")

	// Släng ändringar.
	tm.press("e")
	tm.expect("func main()")
	tm.press("SKRÄP")
	tm.expect("SKRÄPpackage")
	tm.press("\x12") // Ctrl+R
	tm.expect("[J/N]")
	tm.press("j")
	tm.expect("Ändringarna är slängda")
	tm.never("SKRÄP")
}

func TestEditorAccessAndConflict(t *testing.T) {
	b := startBBS(t, nil)
	p, bo, cia, boAcc, ciaAcc := inEditor(t, b, 80, 24)

	// Någon skickar en ändring av samma fil med git medan Bo redigerar.
	bo.press("Bos rad\r")
	bo.expect("osparat")
	file, _ := b.repos.File(p.ID, "main", "README.md")
	if _, _, err := b.repos.WriteFile(p.ID, changeFor("README.md", "Från en push\n", file.Hash)); err != nil {
		t.Fatal(err)
	}
	bo.press("\x13")
	bo.expect("Vad har ändrats?")
	bo.press("\r")
	bo.expect("Filen har ändrats i arkivet")
	bo.press("\x1b")
	bo.expectGone("Filen har ändrats i arkivet")
	if f, _ := b.repos.File(p.ID, "main", "README.md"); f.Text != "Från en push\n" {
		t.Fatal("filen skrevs över utan att någon bekräftade")
	}
	bo.press("\x13")
	bo.expect("Vad har ändrats?")
	bo.press("\r")
	bo.expect("Filen har ändrats i arkivet")
	bo.press("s")
	bo.expect("Sparat som commit")
	if log, _ := b.repos.Log(p.ID, "main", 0, 9); len(log) != 3 {
		t.Fatalf("pushens version ska finnas kvar i historiken: %+v", log)
	}

	// Cia får bara läsrätt: hon lämnar editorn direkt och kommer inte in igen.
	if err := b.core.SetProjectRole(boAcc.ID, p.ID, ciaAcc.ID, core.ProjectRead); err != nil {
		t.Fatal(err)
	}
	cia.expect("› README.md")
	cia.press("e")
	cia.never("kol ")
	if _, _, err := b.core.ProjectWriter(ciaAcc.ID, p.ID); err != core.ErrReadOnly {
		t.Fatalf("Cia med läsrätt: %v", err)
	}
	if _, err := b.core.RecordEdit(ciaAcc.ID, p.ID, "main", "x"); err != core.ErrReadOnly {
		t.Fatalf("Cia antecknar en ändring: %v", err)
	}
}

// Programmet bakom växeln startas om medan två redigerar. Båda kommer
// tillbaka till samma fil, med det osparade kvar och markören där den stod.
func TestEditorSurvivesRestart(t *testing.T) {
	b := startSplitBBS(t, nil)
	p, bo, cia, _, _ := inEditor(t, b, 80, 24)
	bo.press("Osparat från Bo\r")
	cia.expect("Osparat från Bo")
	cia.press("\x1b[1;5F")
	cia.press("Cias halva ra")
	bo.expect("Cias halva ra")
	bo.expect("rad 2, kol 1")

	b.stopBackend()
	bo.expect("Kodbox uppdateras")
	b.startBackend()

	for _, tm := range []*term{bo, cia} {
		tm.expect("hej · README.md")
		tm.expect("Osparat från Bo")
		tm.expect("Cias halva ra")
		tm.expect("osparat")
	}
	bo.expect("rad 2, kol 1")
	cia.expect("rad 5, kol 14")
	if file, _ := b.repos.File(p.ID, "main", "README.md"); strings.Contains(file.Text, "Osparat") {
		t.Fatal("omstarten sparade något i arkivet")
	}

	// De fortsätter där de var, och sparar.
	cia.press("d")
	bo.expect("Cias halva rad")
	cia.press("\x13")
	cia.expect("Vad har ändrats?")
	cia.press("\r")
	cia.expect("Sparat som commit")
	log, _ := b.repos.Log(p.ID, "main", 0, 3)
	if len(log) != 2 || log[0].Author != "Cia" || !strings.Contains(log[0].Message, "Co-authored-by: Bo <bo@kodbox>") {
		t.Fatalf("commiten efter omstart: %+v", log)
	}
}

// Kraschar programmet finns det som skrevs för mer än några sekunder
// sedan kvar som utkast.
func TestEditorDraftSurvivesCrash(t *testing.T) {
	b := startSplitBBS(t, nil)
	_, bo, _, _, _ := inEditor(t, b, 80, 24)
	bo.press("Före kraschen\r")
	bo.expect("Före kraschen")
	time.Sleep(6 * time.Second) // utkast skrivs till disk var femte sekund
	b.crashBackend()
	bo.expect("Kodbox uppdateras")
	b.startBackend()
	bo.expect("[P] Projekt") // efter en krasch vet ingen var sessionen stod
	bo.press("p")
	bo.expect("Enter öppna")
	bo.press("\r")
	bo.expect("[F] Filer")
	bo.press("f")
	bo.expect("osparat i editorn")
}
