package core

import (
	"strings"
	"testing"
	"time"
)

func TestRuns(t *testing.T) {
	f := newFixture(t)
	f.Core.opts.Containers = true
	bo, _ := f.member("Bo")   // ägare
	cia, _ := f.member("Cia") // skrivrätt
	dan, _ := f.member("Dan") // läsrätt
	eva, _ := f.member("Eva") // inte med
	p, err := f.CreateProject(bo.ID, "hej", "")
	if err != nil {
		t.Fatal(err)
	}
	f.AddProjectMember(bo.ID, p.ID, "Cia", ProjectWrite)
	f.AddProjectMember(bo.ID, p.ID, "Dan", ProjectRead)
	const patience = 90 * time.Second

	// Av som standard för kontot.
	if _, err := f.StartRun(bo.ID, p.ID, "main", "abc1234def", patience); err != ErrFeatureOff {
		t.Fatalf("utan funktionen: %v", err)
	}
	for _, a := range []Account{bo, cia, dan, eva} {
		f.SetFeature(f.sysop.ID, a.ID, FeatureRun, true)
	}

	// Utan kommando händer inget, och bara ägaren sätter det.
	if _, err := f.StartRun(bo.ID, p.ID, "main", "abc1234def", patience); err != ErrNoRunCommand {
		t.Fatalf("utan kommando: %v", err)
	}
	if err := f.SetRunCommand(cia.ID, p.ID, "rm -rf /"); err != ErrNotOwner {
		t.Fatalf("skrivrätt satte kommandot: %v", err)
	}
	if err := f.SetRunCommand(eva.ID, p.ID, "ls"); err != ErrNotFound {
		t.Fatalf("utomstående satte kommandot: %v", err)
	}
	if err := f.SetRunCommand(bo.ID, p.ID, strings.Repeat("x", 201)); err != ErrTooLong {
		t.Fatalf("för långt kommando: %v", err)
	}
	if err := f.SetRunCommand(bo.ID, p.ID, "go test\x1b[31m ./..."); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.Project(cia.ID, p.ID); strings.Contains(got.RunCommand, "\x1b") || !strings.HasPrefix(got.RunCommand, "go test") {
		t.Fatalf("kommandot = %q", got.RunCommand)
	}
	f.SetRunCommand(bo.ID, p.ID, "go test ./...")

	// Läsrätt räcker inte, och den som inte är med ser inget projekt.
	if _, err := f.StartRun(dan.ID, p.ID, "main", "abc1234def", patience); err != ErrReadOnly {
		t.Fatalf("läsrätt startade en körning: %v", err)
	}
	if _, err := f.StartRun(eva.ID, p.ID, "main", "abc1234def", patience); err != ErrNotFound {
		t.Fatalf("utomstående startade en körning: %v", err)
	}
	if _, err := f.Runs(eva.ID, p.ID, 10); err != ErrNotFound {
		t.Fatalf("utomstående såg körningarna: %v", err)
	}
	if _, err := f.StartRun(cia.ID, p.ID, "", "", patience); err != ErrEmptyProject {
		t.Fatalf("tomt arkiv: %v", err)
	}

	// En körning i taget per projekt.
	run, err := f.StartRun(cia.ID, p.ID, "main", "abc1234def", patience)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.StartRun(bo.ID, p.ID, "main", "abc1234def", patience); err != ErrRunBusy {
		t.Fatalf("två körningar samtidigt: %v", err)
	}
	if list, _ := f.Runs(dan.ID, p.ID, 10); len(list) != 1 || list[0].Done || list[0].Author != "Cia" {
		t.Fatalf("körningar = %+v", list)
	}

	// Bara den som startade körningen kan avsluta den, och bara en gång.
	if _, err := f.FinishRun(bo.ID, run.ID, 0, false, time.Second, "x"); err != ErrNotFound {
		t.Fatalf("någon annan avslutade körningen: %v", err)
	}
	posted := len(f.rec.posted)
	var long strings.Builder
	for i := 1; i <= 30; i++ {
		long.WriteString("rad ")
		long.WriteString(strings.Repeat("i", i))
		long.WriteString("\n")
	}
	done, err := f.FinishRun(cia.ID, run.ID, 1, false, 4500*time.Millisecond, "\x1b[31mFAIL\x1b[0m\n"+long.String())
	if err != nil {
		t.Fatal(err)
	}
	if done.OK() || done.Result() != "✗ slutkod 1 efter 4,5 s" || strings.Contains(done.Output, "\x1b") {
		t.Fatalf("resultat = %q, utskrift = %q", done.Result(), done.Output)
	}
	if _, err := f.FinishRun(cia.ID, run.ID, 0, false, time.Second, ""); err != ErrNotFound {
		t.Fatalf("körningen avslutades två gånger: %v", err)
	}

	// Resultatet är en rad i projektets kanal, bara för medlemmarna.
	if len(f.rec.posted) != posted+1 {
		t.Fatalf("rader skickade: %d", len(f.rec.posted)-posted)
	}
	m, to := f.rec.posted[posted], f.rec.audiences[len(f.rec.audiences)-1]
	if m.ChannelID != p.ChannelID || m.Author != "Cia" || len(to) != 3 ||
		m.Body != "▶ körde go test ./... på main@abc1234 · ✗ slutkod 1 efter 4,5 s" {
		t.Fatalf("raden = %+v till %v", m, to)
	}
	lines := strings.Split(m.Detail, "\n")
	if len(lines) != 13 || lines[0] != "…" || !strings.HasSuffix(lines[12], strings.Repeat("i", 30)) {
		t.Fatalf("utskriften i kanalen har %d rader: %q", len(lines), m.Detail)
	}
	history, err := f.History(dan.ID, p.ChannelID, 0, 10)
	if err != nil || len(history) != 1 || history[0].Detail != m.Detail {
		t.Fatalf("historiken = %+v, %v", history, err)
	}
	// Den räknas som oläst i kanalen, men huvudmenyn visar den inte.
	if recent, err := f.RecentMessages(bo.ID, 8); err != nil || len(recent) != 0 {
		t.Fatalf("körningen visas i huvudmenyn: %+v, %v", recent, err)
	}
	if news, _ := f.SinceLast(bo.ID, 3); len(news) != 1 || news[0].Unread != 1 || news[0].Runs != 1 || len(news[0].Latest) != 0 {
		t.Fatalf("Sedan sist = %+v", news)
	}

	// En borttagen rad visar inte utskriften heller.
	if err := f.DeleteMessage(bo.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	if history, _ := f.History(dan.ID, p.ChannelID, 0, 10); history[0].Detail != "" || history[0].Body != "" {
		t.Fatalf("borttagen rad = %+v", history[0])
	}

	// En körning som aldrig blev klar spärrar inte projektet för alltid.
	lost, err := f.StartRun(bo.ID, p.ID, "main", "abc1234def", patience)
	if err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(patience + time.Second)
	ok, err := f.StartRun(bo.ID, p.ID, "main", "abc1234def", patience)
	if err != nil {
		t.Fatalf("en förlorad körning spärrar: %v", err)
	}
	if r, _ := f.FinishRun(bo.ID, ok.ID, 0, true, time.Minute, ""); r.Result() != "✗ avbruten efter 60,0 s" {
		t.Fatalf("avbruten = %q", r.Result())
	}
	_ = lost

	// Avstängt på servern nekar allt, och ett borttaget projekt tar körningarna med sig.
	f.Core.opts.Containers = false
	if _, err := f.StartRun(bo.ID, p.ID, "main", "abc1234def", patience); err != ErrRunOff {
		t.Fatalf("avstängt på servern: %v", err)
	}
	if err := f.DeleteProject(bo.ID, p.ID); err != nil {
		t.Fatal(err)
	}
}
