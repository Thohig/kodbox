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
	tm.press("package main\r\rfunc main() {\rprintln(\"hej\")\r")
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

	// Raden i funktionen fick sitt indrag av sig själv, och raden efter
	// samma. Avsluta funktionen, som tar bort indraget, och spara.
	tm.press("\x1b[1;5F") // Ctrl+End
	tm.expect("kol 2")
	tm.press("}")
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

// Var och en ångrar bara sitt eget, också när de skriver i varandras rader.
func TestEditorUndo(t *testing.T) {
	b := startBBS(t, nil)
	_, bo, cia, _, _ := inEditor(t, b, 80, 24)
	bo.press("\x1a") // Ctrl+Z
	bo.expect("Du har inget mer att ångra")
	bo.press("ett två")
	cia.expect("ett två# Hej")
	cia.press("CIA ")
	bo.expect("CIA ")
	bo.press("\x1a")
	cia.expectGone("två")
	bo.press("\x1a")
	cia.expectGone("ett")
	cia.expect("CIA # Hej")
	bo.press("\x19\x19") // Ctrl+Y
	cia.expect("ett två")
	bo.press("\x19")
	bo.expect("Det finns inget att göra om")
	cia.press("\x1a")
	bo.expectGone("CIA")
	bo.expect("ett två# Hej")

	// En borttagen rad kommer tillbaka.
	bo.press("\x0b") // Ctrl+K
	cia.expectGone("Hej")
	bo.press("\x1a")
	cia.expect("ett två# Hej")
}

func TestEditorFindReplaceGoto(t *testing.T) {
	for _, size := range []struct{ cols, rows int }{{80, 24}, {38, 20}} {
		t.Run(fmt.Sprintf("%dx%d", size.cols, size.rows), func(t *testing.T) {
			b := startBBS(t, nil)
			_, bo, cia, _, _ := inEditor(t, b, size.cols, size.rows)
			at := func(line, col int) string {
				if size.cols < 60 {
					return fmt.Sprintf("· %d:%d", line, col)
				}
				return fmt.Sprintf("rad %d, kol %d", line, col)
			}
			paste := func(text string) { bo.press("\x1b[200~" + text + "\x1b[201~") }
			paste(strings.Repeat("rad\n", 60) + "Alfa beta alfa\n")
			cia.expect("4 rad")

			bo.press("\x07") // Ctrl+G
			bo.expect("Gå till rad:")
			bo.press("30:2\r")
			bo.expect(at(30, 2))
			bo.press("\x079999\r")
			bo.expect("Filen har bara")
			bo.press("\x07x\r")
			bo.expect("Skriv ett radnummer")

			// Sökningen börjar där markören står och tar varv.
			bo.press("\x071\r")
			bo.expect(at(1, 1))
			bo.press("\x06") // Ctrl+F
			bo.expect("Sök:")
			bo.press("alfa")
			bo.expect("1 av 2")
			bo.expect(at(61, 1))
			bo.show("Sök")
			bo.press("\r")
			bo.expect("2 av 2")
			bo.expect(at(61, 11))
			bo.press("\r")
			bo.expect("1 av 2")
			bo.press("\x1b[A")
			bo.expect("2 av 2")
			bo.press("q")
			bo.expect("finns inte")
			bo.press("\x7f")
			bo.expect("1 av 2")

			// Byt den första, sedan resten. Allt går att ångra.
			bo.press("\t")
			bo.expect("Ersätt med:")
			paste("gam\x1b[31mma")
			bo.show("Ersätt")
			bo.press("\r")
			cia.press("\x1b[1;5F")
			cia.expect("beta alfa")
			cia.expectGone("Alfa")
			bo.press("\x01") // Ctrl+A
			bo.expect("Bytte på 1 ställe.")
			cia.expectGone("alfa")
			bo.press("\x1a\x1a")
			cia.expect("Alfa beta alfa")

			// Tomt fält söker på samma ord igen.
			bo.press("\x06")
			bo.expect("Sök:")
			bo.press("\r")
			bo.expect("Sök: alfa")
			bo.press("\x1b")
			bo.expectGone("Sök:")
		})
	}
}

func TestEditorIndentAndComment(t *testing.T) {
	b := startBBS(t, nil)
	bo, boKey := b.member("Bo")
	p, err := b.core.CreateProject(bo.ID, "py", "")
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
	tm.expect("Tryck N")
	tm.press("n")
	tm.expect("Ny fil:")
	tm.typeLine("a.py")
	tm.expect("py · a.py")

	// Kolon ger indrag med mellanslag, backsteg tar ett helt steg.
	tm.press("def f():\rif x:\ry = 1\r\x7fz = (2)\r\x7fslut()")
	tm.expect("slut()")
	// Upp till "y = 1": dra ut raden, in igen med tabb, kommentera två rader.
	tm.press("\x1b[A\x1b[A")
	tm.expect("rad 3")
	tm.press("\x1b[Z") // Shift+Tab
	tm.press("\x1b[H\t")
	tm.press("\x15") // Ctrl+U, går till nästa rad
	tm.expect("# y = 1")
	tm.expect("rad 4")
	tm.press("\x1f") // Ctrl+7 på svenskt tangentbord
	tm.expect("# z = (2)")
	tm.show("Kommentarer")
	// Flytta sista raden upp ett steg.
	tm.press("\x1b[1;3A")
	tm.expect("rad 4")
	tm.press("\x13")
	tm.expect("Vad har ändrats?")
	tm.press("\r")
	tm.expect("Sparat, med syntaxfel på rad 4.")
	file, err := b.repos.File(p.ID, "main", "a.py")
	if want := "def f():\n    if x:\n        # y = 1\nslut()\n    # z = (2)\n"; err != nil || file.Text != want {
		t.Fatalf("filen: %q, väntade %q, %v", file.Text, want, err)
	}
}

func TestEditorGoCheck(t *testing.T) {
	for _, size := range []struct{ cols, rows int }{{80, 24}, {38, 20}} {
		t.Run(fmt.Sprintf("%dx%d", size.cols, size.rows), func(t *testing.T) {
			b := startBBS(t, nil)
			bo, boKey := b.member("Bo")
			p, err := b.core.CreateProject(bo.ID, "go", "")
			if err != nil {
				t.Fatal(err)
			}
			tm := b.dial("x", boKey, size.cols, size.rows)
			tm.expect("[P] Projekt")
			tm.press("p")
			tm.expect("Enter öppna")
			tm.press("\r")
			tm.expect("[F] Filer")
			tm.press("f")
			tm.expect("Tryck N")
			tm.press("n")
			tm.expect("Ny fil:")
			tm.typeLine("main.go")
			tm.expect("go · main.go")

			// Felet visas av sig självt, och försvinner när man skriver vidare.
			tm.press("package main\r\rfunc main() {\rx  := (1\r}\r")
			tm.expect("Rad 4: ")
			tm.show("Syntaxfel")
			tm.press("\x0c") // Ctrl+L går till felet i stället för att formatera
			tm.expect("4:")
			tm.press("\x07" + "4\r\x1b[F)")
			tm.expect("(1)")
			tm.expectGone("Rad 4: ")
			tm.press("\x0e") // Ctrl+N
			tm.expect("Inga syntaxfel.")
			tm.press("\x0c")
			tm.expect("Formaterat.")
			tm.expect("x := (1)")
			tm.press("\x1a")
			tm.expect("x  := (1)")
			tm.press("\x19\x0c")
			tm.expect("Koden är redan formaterad.")

			// Det går att spara trasig kod, men det syns.
			tm.press("\x1b[1;5F}")
			tm.expect("Rad 6: ")
			tm.press("\x13")
			tm.expect("Vad har ändrats?")
			tm.press("\r")
			tm.expect("Sparat, med syntaxfel på rad 6.")
			if file, err := b.repos.File(p.ID, "main", "main.go"); err != nil || !strings.HasSuffix(file.Text, "}\n}\n") {
				t.Fatalf("filen: %q, %v", file.Text, err)
			}
		})
	}
}
