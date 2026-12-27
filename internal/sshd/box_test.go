package sshd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kodbox/internal/config"
	"kodbox/internal/core"
)

// fakePodman är ett skript som beter sig som podman för det Kodbox
// använder: en "container" är en mapp, och terminalen i den är ett
// vanligt skal i mappen. Det provar allt utom själva isoleringen.
const fakePodman = `#!/bin/sh
D="%s"
echo "$@" >> "$D/log"
name=""
for a in "$@"; do last="$a"; case "$a" in kodbox-p*|kodbox-once-p*) name="$a";; esac; done
case "$1" in
container) test -d "$D/c/$name" ;;
ps) ls "$D/c" ;;
rm) rm -rf "$D/c/$name" ;;
run)
  mkdir -p "$D/c/$name/work"
  case "$*" in *--interactive*)
    cd "$D/c/$name/work" && tar -xf - || exit 125
    case "$*" in
    # Som podman: avbryt efter --timeout.
    *"--timeout 10 "*) perl -e 'alarm 10; exec @ARGV' sh -c "$last" </dev/null; code=$? ;;
    *) sh -c "$last" </dev/null; code=$? ;;
    esac
    rm -rf "$D/c/$name"; exit $code ;;
  esac ;;
exec)
  cd "$D/c/$name/work" || exit 125
  case "$*" in
  *" tar "*) exec tar -xf - ;;
  *) PS1='box$ ' exec sh -i ;;
  esac ;;
esac
`

func boxBBS(t *testing.T, perAccount int) (*bbs, string) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "c"), 0o755)
	script := filepath.Join(dir, "podman")
	if err := os.WriteFile(script, []byte(strings.Replace(fakePodman, "%s", dir, 1)), 0o755); err != nil {
		t.Fatal(err)
	}
	b := startBBSWith(t, false, func(cfg *config.Config) {
		cfg.Limits.ChatMessages = 1000
		cfg.Containers = config.Containers{Enabled: true, Command: script, Image: "testbild", PerAccount: perAccount}
	})
	return b, dir
}

func TestRunOffByDefault(t *testing.T) {
	b := startBBS(t, nil)
	bo, key := b.member("Bo")
	p, _ := b.core.CreateProject(bo.ID, "hej", "")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureRun, true)
	if _, _, err := b.core.RunAccess(bo.ID, p.ID); err != core.ErrRunOff {
		t.Fatalf("avstängt på servern: %v", err)
	}
	tm := b.dial("x", key, 80, 24)
	tm.press("p")
	tm.expect("Enter öppna")
	tm.press("\r")
	tm.expect("[F] Filer")
	tm.never("[R] Kör")
}

func TestRunInContainer(t *testing.T) {
	b, dir := boxBBS(t, 1)
	bo, key := b.member("Bo")
	cia, _ := b.member("Cia")
	p, err := b.core.CreateProject(bo.ID, "hej", "")
	if err != nil {
		t.Fatal(err)
	}
	b.pushSample(t, p, bo)
	other, _ := b.core.CreateProject(bo.ID, "annat", "")

	open := func(tm *term, row string) {
		tm.expect("[P] Projekt")
		tm.press("p")
		tm.expect("Enter öppna")
		tm.press(row + "\r")
		tm.expect("[F] Filer")
	}

	// Av som standard för kontot, och bara för den som är med i projektet.
	tm := b.dial("x", key, 80, 24)
	open(tm, "\x1b[B")
	tm.expect("git clone")
	tm.never("[R] Kör")
	if _, _, err := b.core.RunAccess(bo.ID, p.ID); err != core.ErrFeatureOff {
		t.Fatalf("utan funktionen: %v", err)
	}
	for _, a := range []core.Account{bo, cia} {
		b.core.SetFeature(b.sysop.ID, a.ID, core.FeatureRun, true)
	}
	if _, _, err := b.core.RunAccess(cia.ID, p.ID); err == nil {
		t.Fatal("Cia är inte med i projektet men får köra dess kod")
	}
	tm.expect("[R] Kör koden i en container")
	tm.never("[X] Stoppa")

	// In i containern: koden finns där, och det är en riktig terminal.
	tm.press("r")
	tm.expect("Startar en container med projektets kod")
	tm.expect("box$")
	tm.typeLine("cat README.md")
	tm.expect("# Hej")
	tm.typeLine("echo ny rad > egen.txt; test -t 0 && echo terminal")
	tm.expect("terminal")
	tm.show("I containern")
	tm.typeLine("exit")
	tm.expect("Containern finns kvar i högst 2 timmar")
	tm.expect("[X] Stoppa containern")

	// Gränserna och isoleringen står i kommandot som startade den.
	log, _ := os.ReadFile(filepath.Join(dir, "log"))
	for _, want := range []string{"--network none", "--read-only", "--cap-drop all", "no-new-privileges", "--memory 512m", "--memory-swap 512m",
		"--cpus 1.00", "--pids-limit 128", "--timeout 7200", "--pull never", "/work:rw,exec,nosuid,nodev,size=128m", "testbild sleep infinity"} {
		if !strings.Contains(string(log), want) {
			t.Fatalf("containern startades utan %q:\n%s", want, log)
		}
	}

	// In igen: samma container, med det som gjordes där.
	tm.press("r")
	tm.expect("Ansluter till din container")
	tm.expect("box$")
	tm.typeLine("cat egen.txt")
	tm.expect("ny rad")
	tm.typeLine("exit")
	tm.expect("[X] Stoppa containern")
	if strings.Count(string(log), "run --detach") != 1 {
		t.Fatalf("containern startades mer än en gång:\n%s", log)
	}

	// Gränsen per konto: ett projekt till går inte.
	tm.press("\x1b")
	tm.expect("Enter öppna")
	_ = other
	tm.press("\x1b[A\r")
	tm.expect("[R] Kör koden i en container")
	tm.never("[X] Stoppa")
	tm.press("r")
	tm.expect("Du har redan så många containrar igång som du får ha")

	// Stoppa den första, och då går det.
	tm.press("\x1b")
	tm.expect("Enter öppna")
	tm.press("\x1b[B\r")
	tm.expect("[X] Stoppa containern")
	tm.press("x")
	tm.expect("Containern är stoppad och borttagen.")
	tm.never("[X] Stoppa")
	if entries, _ := os.ReadDir(filepath.Join(dir, "c")); len(entries) != 0 {
		t.Fatalf("containern finns kvar: %v", entries)
	}

	// Sysop slår av funktionen: valet försvinner och reglerna nekar.
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureRun, false)
	tm.expectGone("[R] Kör")
	tm.press("r")
	tm.never("Startar en container")
}

func TestRunNarrowAndDisabled(t *testing.T) {
	b, _ := boxBBS(t, 2)
	bo, key := b.member("Bo")
	p, _ := b.core.CreateProject(bo.ID, "hej", "")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureRun, true)
	tm := b.dial("x", key, 38, 20)
	tm.expect("Projekt")
	tm.press("p")
	tm.expect("hej")
	tm.press("\r")
	tm.expect("[R] Kör koden i en container")
	tm.show("Projekt, smalt")
	// Ett tomt projekt ger en tom container.
	tm.press("r")
	tm.expect("box$")
	tm.typeLine("ls | wc -l")
	tm.expect("0")
	// Ett avstängt konto kastas ut även ur containern.
	if err := b.core.DisableAccount(b.sysop.ID, bo.ID, "test"); err != nil {
		t.Fatal(err)
	}
	tm.expectHangUp()
	_ = p
}
