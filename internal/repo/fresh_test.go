package repo_test

import (
	"context"
	"testing"
	"time"

	"kodbox/internal/repo"
	"kodbox/internal/repo/repotest"
)

// Fresh är det bevakningen berättar om: varje commit en gång, även när
// grenen här inte kan flyttas fram, och aldrig det som kom härifrån.
func TestFetchFresh(t *testing.T) {
	srv := repotest.New(t)
	srv.Allow("tok", true)
	srv.Repo(t, "bo/hej")
	store, err := repo.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(1); err != nil {
		t.Fatal(err)
	}
	remote := repo.Remote{URL: srv.URL + "/git/bo/hej.git", Username: "bo", Password: "tok"}
	fetch := func() map[string]repo.BranchSync {
		t.Helper()
		list, err := store.Fetch(context.Background(), 1, remote)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]repo.BranchSync{}
		for _, s := range list {
			m[s.Branch] = s
		}
		return m
	}
	write := func(file string) {
		t.Helper()
		if _, _, err := store.WriteFile(1, repo.Change{Branch: "main", Path: file, Content: "x\n", Author: "Bo", Email: "bo@kodbox", Message: "Härifrån", When: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}

	srv.Commit(t, "bo/hej", "main", "a", "a\n")
	fetch()
	if got := fetch()["main"]; got.FreshCount != 0 {
		t.Fatalf("inget nytt: %+v", got)
	}

	// Två nya på main, och en gren som bygger på dem: de räknas en gång.
	srv.Commit(t, "bo/hej", "main", "b", "b\n")
	tip := srv.Commit(t, "bo/hej", "main", "c", "c\n")
	srv.Commit(t, "bo/hej", "annan", "d", "d\n")
	got := fetch()
	if m := got["main"]; m.FreshCount != 2 || len(m.Fresh) != 2 || m.Fresh[0].Hash != tip || m.Fresh[0].Author != "Github" {
		t.Fatalf("main: %+v", m)
	}
	if a := got["annan"]; a.FreshCount != 1 || a.Fresh[0].Subject != "Ändrade d" {
		t.Fatalf("annan: %+v", a)
	}

	// Det som skickas härifrån är inte nytt.
	write("e")
	if _, err := store.Push(context.Background(), 1, remote); err != nil {
		t.Fatal(err)
	}
	if m := fetch()["main"]; m.FreshCount != 0 {
		t.Fatalf("vår egen commit räknades: %+v", m)
	}

	// Grenarna går isär: grenen här rörs inte, men det nya sägs, en gång.
	write("f")
	srv.Commit(t, "bo/hej", "main", "g", "g\n")
	if m := fetch()["main"]; m.State != repo.SyncDiverged || m.FreshCount != 1 || m.Fresh[0].Subject != "Ändrade g" {
		t.Fatalf("isär: %+v", m)
	}
	if m := fetch()["main"]; m.State != repo.SyncDiverged || m.FreshCount != 0 {
		t.Fatalf("isär igen: %+v", m)
	}
}
