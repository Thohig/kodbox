package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/edit"
	"kodbox/internal/repo"
	"kodbox/internal/store"
)

// Go-projektet ska gå att köra som det är, utan nät och med sitt eget
// kommando.
func TestGoExampleRuns(t *testing.T) {
	dir := t.TempDir()
	for name, text := range goExampleFiles("") {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "-c", examples["go-grunder"].command)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
	started := time.Now()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"ok", "== variabler ==", "== samtidigt ==", "räknat till 100", "orkade inte vänta", "räddade: runtime error"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("utskriften saknar %q:\n%s", want, out)
		}
	}
	t.Logf("%v\n%s", time.Since(started), out)
}

func TestPythonExampleRuns(t *testing.T) {
	// Den första som är ny nog: match kom i 3.10.
	python := ""
	for _, name := range []string{"python3", "python3.13", "python3.12"} {
		if exec.Command(name, "-c", "import sys; sys.exit(sys.version_info < (3, 10))").Run() == nil {
			python = name
			break
		}
	}
	if python == "" {
		t.Skip("Python 3.10 eller senare finns inte")
	}
	dir := t.TempDir()
	for name, text := range pythonExampleFiles("") {
		if problems := edit.Check(name, text); len(problems) > 0 {
			t.Errorf("%s: %v", name, problems)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "-c", strings.ReplaceAll(examples["python-grunder"].command, "python3", python))
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"Ran 6 tests", "OK", "== variabler ==", "== filer ==", "går åt norr", "filen finns kvar: False"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("utskriften saknar %q", want)
		}
	}
	t.Logf("%s", out)
}

func TestExampleCommand(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "kodbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repos, err := repo.New(filepath.Join(dir, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	app := core.New(db, core.Options{Repos: repos, ProjectsPerAccount: 5, MembersPerProject: 5})
	for _, args := range [][]string{nil, {"Bo"}, {"Bo", "finns-inte"}} {
		if err := cmdExample(config.Config{}, app, repos, args); err == nil {
			t.Fatalf("%v gick bra", args)
		}
	}
}
