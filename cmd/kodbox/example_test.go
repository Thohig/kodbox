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
