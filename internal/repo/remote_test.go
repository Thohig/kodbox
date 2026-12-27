package repo_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"kodbox/internal/repo"
	"kodbox/internal/repo/repotest"
)

func find(t *testing.T, list []repo.BranchSync, branch string) repo.BranchSync {
	t.Helper()
	for _, s := range list {
		if s.Branch == branch {
			return s
		}
	}
	t.Fatalf("grenen %s saknas i %+v", branch, list)
	return repo.BranchSync{}
}

func TestFetchAndPush(t *testing.T) {
	srv := repotest.New(t)
	srv.Allow("läs", false)
	srv.Allow("skriv", true)
	srv.Repo(t, "bo/hej")
	first := srv.Commit(t, "bo/hej", "main", "README.md", "# Hej\n")

	store, err := repo.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(1); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	remote := func(token string) repo.Remote {
		return repo.Remote{URL: srv.URL + "/git/bo/hej.git", Username: "x-access-token", Password: token}
	}

	// Fel token, och ett arkiv som inte finns.
	if _, err := store.Fetch(ctx, 1, remote("fel")); !errors.Is(err, repo.ErrRemoteAuth) {
		t.Fatalf("fel token: %v", err)
	}
	missing := remote("läs")
	missing.URL = srv.URL + "/git/bo/saknas.git"
	if _, err := store.Fetch(ctx, 1, missing); err == nil {
		t.Fatal("ett arkiv som inte finns gick att hämta")
	}

	// Första hämtningen till ett tomt arkiv skapar grenen.
	got, err := store.Fetch(ctx, 1, remote("läs"))
	if err != nil {
		t.Fatal(err)
	}
	if s := find(t, got, "main"); s.State != repo.SyncNew || s.Commits != 1 || s.Subject != "Ändrade README.md" {
		t.Fatalf("första hämtningen: %+v", s)
	}
	if refs, _ := store.Refs(1); refs["main"] != first {
		t.Fatalf("main här: %v, där: %s", refs, first)
	}
	if file, err := store.File(1, "main", "README.md"); err != nil || file.Text != "# Hej\n" {
		t.Fatalf("filen: %+v, %v", file, err)
	}
	if got, _ := store.Fetch(ctx, 1, remote("läs")); find(t, got, "main").State != repo.SyncSame {
		t.Fatalf("andra hämtningen: %+v", got)
	}

	// Andra sidan går vidare: grenen här flyttas fram.
	second := srv.Commit(t, "bo/hej", "main", "a.txt", "a\n")
	srv.Commit(t, "bo/hej", "försök", "b.txt", "b\n")
	got, _ = store.Fetch(ctx, 1, remote("läs"))
	if s := find(t, got, "main"); s.State != repo.SyncUpdated || s.Commits != 1 {
		t.Fatalf("framflyttad: %+v", s)
	}
	if s := find(t, got, "försök"); s.State != repo.SyncNew {
		t.Fatalf("ny gren: %+v", s)
	}

	// En ändring här. Läs-token får inte skicka, skriv-token får.
	change := repo.Change{Branch: "main", Path: "c.txt", Content: "c\n", Author: "Bo", Email: "bo@kodbox", Message: "Lade till c.txt\n", When: time.Now()}
	ours, _, err := store.WriteFile(1, change)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Fetch(ctx, 1, remote("läs")); find(t, got, "main").State != repo.SyncAhead {
		t.Fatalf("hämtning när vi ligger före: %+v", got)
	}
	if _, err := store.Push(ctx, 1, remote("läs")); !errors.Is(err, repo.ErrRemoteAuth) {
		t.Fatalf("skicka med läs-token: %v", err)
	}
	if srv.Head("bo/hej", "main") != second {
		t.Fatal("något skickades med läs-token")
	}
	got, err = store.Push(ctx, 1, remote("skriv"))
	if err != nil {
		t.Fatal(err)
	}
	if s := find(t, got, "main"); s.State != repo.SyncUpdated || s.Commits != 1 || s.Subject != "Lade till c.txt" {
		t.Fatalf("skickat: %+v", s)
	}
	if srv.Head("bo/hej", "main") != ours {
		t.Fatal("andra sidan fick inte vår commit")
	}

	// Båda sidor går vidare: inget skrivs över åt något håll.
	theirs := srv.Commit(t, "bo/hej", "main", "d.txt", "d\n")
	got, _ = store.Push(ctx, 1, remote("skriv"))
	if s := find(t, got, "main"); s.State != repo.SyncAhead {
		t.Fatalf("skicka när de har något vi inte hämtat: %+v", s)
	}
	change.Path, change.Message = "e.txt", "Lade till e.txt\n"
	mine, _, _ := store.WriteFile(1, change)
	got, _ = store.Fetch(ctx, 1, remote("läs"))
	if s := find(t, got, "main"); s.State != repo.SyncDiverged {
		t.Fatalf("hämtning när grenarna gått isär: %+v", s)
	}
	got, _ = store.Push(ctx, 1, remote("skriv"))
	if s := find(t, got, "main"); s.State != repo.SyncDiverged {
		t.Fatalf("sändning när grenarna gått isär: %+v", s)
	}
	if refs, _ := store.Refs(1); refs["main"] != mine || srv.Head("bo/hej", "main") != theirs {
		t.Fatal("en gren skrevs över")
	}
}
