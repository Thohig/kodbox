package sshd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kodbox/internal/core"
)

// openEditorAt öppnar filen med namnet i projektets rot.
func openEditorAt(tm *term, file string) {
	tm.t.Helper()
	tm.expect("[P] Projekt")
	tm.press("p")
	tm.expect("Enter öppna")
	tm.press("\r")
	tm.expect("[F] Filer")
	tm.press("f")
	tm.expect(file)
	for range 20 {
		if strings.Contains(tm.text(), "› "+file) {
			break
		}
		tm.press("\x1b[B")
		tm.pause()
	}
	tm.expect("› " + file)
	tm.press("e")
	tm.expect("kol 1")
}

func navProject(t *testing.T, b *bbs) (core.Project, core.Account, *term) {
	t.Helper()
	bo, boKey := b.member("Bo")
	p, err := b.core.CreateProject(bo.ID, "nav", "")
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"main.go": "package main\n\nfunc main() {\n\thälsa(\"hej\")\n}\n",
		"util.go": "package main\n\nimport \"fmt\"\n\n// hälsa skriver ut en hälsning.\nfunc hälsa(text string) {\n\tfmt.Println(text)\n}\n\nfunc hälsaAlla() {}\n",
	} {
		if _, _, err := b.repos.WriteFile(p.ID, changeFor(name, text, "")); err != nil {
			t.Fatal(err)
		}
	}
	return p, bo, b.dial("x", boKey, 80, 24)
}

func TestEditorNavigate(t *testing.T) {
	b := startBBS(t, nil)
	p, _, tm := navProject(t, b)
	openEditorAt(tm, "main.go")

	// Till definitionen i en annan fil, och tillbaka.
	tm.press("\x074:3\r")
	tm.expect("rad 4, kol 3")
	tm.press("\x04") // Ctrl+D
	tm.expect("nav · util.go")
	tm.expect("rad 6, kol 6")
	tm.press("\x02") // Ctrl+B
	tm.expect("nav · main.go")
	tm.expect("rad 4, kol 3")

	// Funktionslistan, med filter.
	tm.press("\x04")
	tm.expect("nav · util.go")
	tm.press("\x14") // Ctrl+T
	tm.expect("Gå till:")
	tm.expect("func hälsaAlla")
	tm.show("Funktioner")
	tm.press("alla")
	tm.expectGone("func hälsa(")
	tm.press("\r")
	tm.expect("rad 10, kol 6")

	// Sök i alla filer, även i det osparade.
	tm.press("\x1b[1;5F// osparad hälsning")
	tm.expect("osparat")
	tm.press("\x06hälsa")
	tm.expect("Sök: hälsa")
	tm.press("\x01") // Ctrl+A
	tm.expect("Sök i alla filer: hälsa")
	tm.expect("main.go:4")
	tm.expect("util.go:6")
	tm.never("osparad")
	tm.press("\x7f")
	tm.expect("Enter söker.")
	tm.press("\r")
	tm.expect("osparad hälsning")
	tm.show("Sök i alla filer")
	tm.press("\x1b")
	tm.expect("kol ")

	// Komplettering: flera förslag, sedan bara ett.
	tm.press("\x1b[1;5F\rhäl\t")
	tm.expect("hälsning  hälsaAlla  hälsa")
	tm.show("Förslag")
	tm.press("\t\r")
	tm.expect("12 hälsaAlla")
	tm.press("()\r")
	tm.press("Prin\t")
	tm.expect("13 Println")

	// Ändringarna innan man sparar.
	tm.press("\x13")
	tm.expect("Vad har ändrats?")
	tm.press("\x04")
	tm.expect("Ändringar mot arkivet")
	tm.expect("+hälsaAlla()")
	tm.expect("@@ ")
	tm.show("Ändringar")
	tm.press("\x1b")
	tm.expect("Vad har ändrats?")
	tm.press("\x1b")
	tm.expectGone("Vad har ändrats?")
	tm.press("\x11") // Ctrl+Q
	tm.expect("Tangenter i editorn")
	tm.show("Hjälp")
	tm.press("\x1b")
	tm.expect("rad 13")
	if file, _ := b.repos.File(p.ID, "main", "util.go"); strings.Contains(file.Text, "osparad") {
		t.Fatal("något sparades")
	}
}

// Den som bara får läsa kan söka, men ser inte de andras utkast.
func TestSearchReadOnly(t *testing.T) {
	b := startBBS(t, nil)
	p, bo, tm := navProject(t, b)
	_, danKey := b.member("Dan")
	if err := b.core.AddProjectMember(bo.ID, p.ID, "Dan", core.ProjectRead); err != nil {
		t.Fatal(err)
	}
	openEditorAt(tm, "main.go")
	tm.press("// hemligt utkast\r")
	tm.expect("osparat")

	dan := b.dial("x", danKey, 80, 24)
	dan.expect("[P] Projekt")
	dan.press("p")
	dan.expect("Enter öppna")
	dan.press("\r")
	dan.expect("[F] Filer")
	dan.press("f")
	dan.expect("S sök")
	dan.press("s")
	dan.expect("Sök i alla filer:")
	dan.press("hemligt\r")
	dan.expect("Finns inte i någon fil.")
	dan.press("\x7f\x7f\x7f\x7f\x7f\x7f\x7fPrintln\r")
	dan.expect("util.go:7")
	dan.press("\r")
	dan.expect("nav · util.go")
	dan.expect("func hälsa(")
	dan.press("\x1b")
	dan.expect("› util.go")
}

func TestDraftRun(t *testing.T) {
	b, dir := boxBBS(t, 1)
	p, bo, tm := navProject(t, b)
	openEditorAt(tm, "main.go")
	tm.press("\x10") // Ctrl+P
	tm.expect("Funktionen är inte påslagen för ditt konto")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureRun, true)
	tm.press("\x10")
	tm.expect("Projektet har inget kör-kommando")
	if err := b.core.SetRunCommand(bo.ID, p.ID, "head -1 main.go; echo ./util.go:7:2: fel här; echo main.go:4: och här; exit 1"); err != nil {
		t.Fatal(err)
	}

	// Det osparade körs, och resultatet visas under koden.
	tm.press("// utkastet\r")
	tm.press("\x10")
	tm.expect("✗ slutkod 1")
	tm.expect("1 osparad fil")
	tm.expect("fel här")
	tm.show("Provkört utkast")
	tm.press("\x0f") // Ctrl+O
	tm.expectGone("func main()")
	tm.expect("// utkastet")
	tm.press("\x1b")
	tm.expect("func main()")

	// Ctrl+N går till platserna i utskriften, även i en annan fil.
	tm.press("\x0e")
	tm.expect("nav · util.go")
	tm.expect("rad 7, kol 2")
	tm.expect("✗ slutkod 1")
	tm.press("\x0e")
	tm.expect("nav · main.go")
	tm.expect("rad 4, kol 1")
	tm.press("\x1b")
	tm.expectGone("slutkod")
	tm.expect("nav · main.go")

	// Inget sparades, antecknades eller hamnade i kanalen.
	if file, _ := b.repos.File(p.ID, "main", "main.go"); strings.Contains(file.Text, "utkastet") {
		t.Fatal("utkastet sparades")
	}
	if list, _ := b.core.Runs(bo.ID, p.ID, 10); len(list) != 0 {
		t.Fatalf("körningar = %d", len(list))
	}

	// En körning som pågår avbryts med Esc.
	if err := b.core.SetRunCommand(bo.ID, p.ID, "sleep 30"); err != nil {
		t.Fatal(err)
	}
	tm.press("\x10")
	tm.expect("kör ...")
	tm.press("\x10")
	tm.expect("Det körs redan.")
	tm.press("\x1b")
	tm.expectGone("sleep 30")
	log, _ := os.ReadFile(filepath.Join(dir, "log"))
	for _, want := range []string{"kodbox-once-p", "-a", "--network none", "--read-only", "--cap-drop all", "--timeout 60"} {
		if !strings.Contains(string(log), want) {
			t.Fatalf("körningen startades utan %q:\n%s", want, log)
		}
	}
	tm.waitFor(func() bool { entries, _ := os.ReadDir(filepath.Join(dir, "c")); return len(entries) == 0 })
}

func TestEditorPythonCheck(t *testing.T) {
	if exec.Command("python3", "-c", "").Run() != nil {
		t.Skip("python3 finns inte")
	}
	b, dir := boxBBS(t, 1)
	p, bo, _ := navProject(t, b)
	if _, _, err := b.repos.WriteFile(p.ID, changeFor("a.py", "def f(x):\n    return x\n", "")); err != nil {
		t.Fatal(err)
	}
	key := newSigner(t)
	code, err := b.core.CreateKeyCode(bo.ID)
	if err != nil {
		t.Fatal(err)
	}
	tm := b.dial("x", key, 80, 24)
	tm.expect("Kod:")
	tm.typeLine(code)
	openEditorAt(tm, "a.py")

	// Den snabba kontrollen klagar av sig själv.
	tm.press("print((1)\r")
	tm.expect("Rad 1: '(' was never closed")
	tm.show("Python, snabb kontroll")
	tm.press("\x0e") // Ctrl+N
	tm.expect("rad 1, kol 6")
	tm.press("\x1b[F)")
	tm.expectGone("was never closed")

	// Utan rätt att köra kod finns bara den snabba kontrollen.
	tm.press("\x0e")
	tm.expect("Den snabba kontrollen hittar inga syntaxfel.")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureRun, true)
	tm.press("\x0e")
	tm.expect("Python hittar inga syntaxfel.")

	// Ett fel som bara riktiga Python ser. Koden körs aldrig.
	tm.press("\x1b[1;5F")
	tm.press("open('spår', 'w')\rx = 'å' 1\r")
	tm.expect("x = 'å' 1")
	tm.press("\x0e")
	tm.expect("Rad 5: invalid syntax")
	tm.expect("rad 5, kol 9")
	tm.show("Python, hela kontrollen")
	if found, _ := filepath.Glob(filepath.Join(dir, "c", "*", "work", "sp*")); len(found) != 0 {
		t.Fatalf("koden kördes: %v", found)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "log"))
	if !strings.Contains(string(log), "python3 -I -c") || !strings.Contains(string(log), "--network none") {
		t.Fatalf("containern:\n%s", log)
	}
}
