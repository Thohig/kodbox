package core

import (
	"strings"
	"testing"
)

func TestGitHubWatch(t *testing.T) {
	f := newFixture(t)
	f.Core.opts.GitHub = true
	bo, _ := f.member("Bo")
	cia, _ := f.member("Cia")
	p, err := f.CreateProject(bo.ID, "hej", "")
	if err != nil {
		t.Fatal(err)
	}
	f.AddProjectMember(bo.ID, p.ID, "Cia", ProjectWrite)
	for _, a := range []Account{bo, cia} {
		if err := f.SetFeature(f.sysop.ID, a.ID, FeatureGitHub, true); err != nil {
			t.Fatal(err)
		}
		if err := f.SetGitHubToken(a.ID, "tok-"+a.Name, GitHubIdentity{Login: a.Name, UserID: a.ID}); err != nil {
			t.Fatal(err)
		}
	}
	wantErr(t, f.SetGitHubWatch(bo.ID, p.ID, true), ErrNotConnected)
	if err := f.ConnectGitHub(bo.ID, p.ID, "bo/hej"); err != nil {
		t.Fatal(err)
	}
	wantErr(t, f.SetGitHubWatch(cia.ID, p.ID, true), ErrNotOwner)
	wantErr(t, f.SetGitHubWatch(f.sysop.ID, p.ID, true), ErrFeatureOff)

	history := func() []Message {
		t.Helper()
		list, err := f.History(cia.ID, p.ChannelID, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	news := []GitHubNews{{Branch: "main", Count: 10, Diverged: true}}
	for range 10 {
		news[0].Commits = append(news[0].Commits, GitHubCommit{"abc1234", "Rubrik\x1b[2J", "Dan"})
	}
	post := func(repo string) {
		t.Helper()
		if err := f.PostGitHubNews(bo.ID, p.ID, repo, news); err != nil {
			t.Fatal(err)
		}
	}
	post("bo/hej") // inte bevakat
	if err := f.SetGitHubWatch(bo.ID, p.ID, true); err != nil {
		t.Fatal(err)
	}
	post("bo/annat") // arkivet byttes under tiden
	if got := history(); len(got) != 0 {
		t.Fatalf("skrevs ändå: %+v", got)
	}
	post("bo/hej")
	got := history()
	if len(got) != 1 || got[0].Kind != KindGitHub || got[0].Body != "10 nya commits på main" {
		t.Fatalf("raden: %+v", got)
	}
	lines := strings.Split(got[0].Detail, "\n")
	if len(lines) != 10 || !strings.HasSuffix(lines[0], " · Dan") || strings.Contains(got[0].Detail, "\x1b") ||
		lines[8] != "… och 2 till" || !strings.Contains(lines[9], "egna ändringar") {
		t.Fatalf("detaljerna: %q", lines)
	}
	// Raden är ny för alla, även för ägaren vars token användes.
	for _, a := range []Account{bo, cia} {
		since, err := f.SinceLast(a.ID, 5)
		if err != nil || len(since) != 1 || since[0].Unread != 1 || len(since[0].Latest) != 1 {
			t.Fatalf("olästa för %s: %+v, %v", a.Name, since, err)
		}
		recent, err := f.RecentMessages(a.ID, 5)
		if err != nil || len(recent) != 1 || !recent[0].Unread {
			t.Fatalf("rutan för %s: %+v, %v", a.Name, recent, err)
		}
	}

	// Ett fel sägs en gång, och en ny token nollställer det.
	watched := func() WatchedProject {
		t.Helper()
		list, err := f.GitHubWatched()
		if err != nil || len(list) != 1 || list[0].OwnerID != bo.ID {
			t.Fatalf("bevakade: %+v, %v", list, err)
		}
		return list[0]
	}
	for range 2 {
		if err := f.SetGitHubWatchProblem(watched(), "trasigt"); err != nil {
			t.Fatal(err)
		}
	}
	if got := history(); len(got) != 2 || watched().Problem != "trasigt" {
		t.Fatalf("felet: %+v", got)
	}
	f.SetGitHubToken(bo.ID, "tok-ny", GitHubIdentity{Login: "Bo", UserID: 1})
	if watched().Problem != "" {
		t.Fatal("felet låg kvar efter ny token")
	}

	// Samma arkiv igen ändrar inget, ett annat slår av bevakningen.
	f.ConnectGitHub(bo.ID, p.ID, "bo/hej")
	watched()
	f.ConnectGitHub(bo.ID, p.ID, "bo/annat")
	if list, _ := f.GitHubWatched(); len(list) != 0 {
		t.Fatalf("bevakas efter byte: %+v", list)
	}
}
