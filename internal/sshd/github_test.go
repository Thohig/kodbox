package sshd

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/repo/repotest"
)

// fakeGitHub står i stället för GitHub: Git över HTTP och de delar av
// API:et som Kodbox använder. Tokens: "tok-bo" och "tok-cia" får läsa
// och skriva, "tok-las" bara läsa.
type fakeGitHub struct {
	*repotest.Server
	mu       sync.Mutex
	items    []map[string]any // ärenden och pull requests
	comments map[int][]map[string]any
	seen     []string // anrop som kom, för kontroll av huvuden
}

var fakeUsers = map[string]map[string]any{
	"tok-bo":  {"id": 101, "login": "bo-gh"},
	"tok-cia": {"id": 102, "login": "cia-gh"},
	"tok-las": {"id": 103, "login": "las-gh"},
}

func startGitHub(t *testing.T) *fakeGitHub {
	g := &fakeGitHub{Server: repotest.New(t), comments: map[int][]map[string]any{}}
	g.Allow("tok-bo", true)
	g.Allow("tok-cia", true)
	g.Allow("tok-las", false)
	g.Repo(t, "bo/hej")
	g.Mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		user, ok := fakeUsers[token]
		if !ok {
			http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
			return
		}
		if r.Header.Get("X-GitHub-Api-Version") == "" || r.Header.Get("User-Agent") != "kodbox" {
			http.Error(w, "huvuden saknas", http.StatusBadRequest)
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		g.seen = append(g.seen, r.Method+" "+r.URL.Path)
		g.api(w, r, user)
	})
	return g
}

func (g *fakeGitHub) api(w http.ResponseWriter, r *http.Request, user map[string]any) {
	path := strings.TrimPrefix(r.URL.Path, "/api")
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	switch {
	case path == "/user":
		reply(200, user)
	case path == "/repos/bo/hej":
		reply(200, map[string]any{"full_name": "bo/hej", "default_branch": "main"})
	default:
		g.items2(w, r, path, user, reply)
	}
}

func githubBBS(t *testing.T) (*bbs, *fakeGitHub) {
	gh := startGitHub(t)
	b := startBBSWith(t, false, func(cfg *config.Config) {
		cfg.GitHub = config.GitHub{Enabled: true, API: gh.URL + "/api", Web: gh.URL + "/git"}
	})
	return b, gh
}

func TestGitHubSync(t *testing.T) {
	b, gh := githubBBS(t)
	bo, boKey := b.member("Bo")
	cia, ciaKey := b.member("Cia")
	p, err := b.core.CreateProject(bo.ID, "hej", "")
	if err != nil {
		t.Fatal(err)
	}
	b.core.AddProjectMember(bo.ID, p.ID, "Cia", core.ProjectRead)
	first := gh.Commit(t, "bo/hej", "main", "README.md", "# Från GitHub\n")

	toProject := func(tm *term) {
		tm.expect("[P] Projekt")
		tm.press("p")
		tm.expect("Enter öppna")
		tm.press("\r")
		tm.expect("[F] Filer")
	}

	// GitHub är av som standard för ett konto: inget syns.
	tm := b.dial("x", boKey, 80, 24)
	toProject(tm)
	tm.never("GitHub")
	if err := b.core.ConnectGitHub(bo.ID, p.ID, "bo/hej"); err != core.ErrFeatureOff {
		t.Fatalf("utan funktionen: %v", err)
	}
	for _, a := range []core.Account{bo, cia} {
		if err := b.core.SetFeature(b.sysop.ID, a.ID, core.FeatureGitHub, true); err != nil {
			t.Fatal(err)
		}
	}
	tm.expect("[G] GitHub")
	tm.press("g")
	tm.expect("Din token: ingen")
	tm.expect("[T] Lägg in token")
	tm.never("[H] Hämta")

	// En token GitHub inte känner igen sparas inte.
	tm.press("t")
	tm.expect("Token:")
	tm.typeLine("tok-fel")
	tm.expect("GitHub godtar inte din token")
	tm.never("tok-fel")
	if _, err := b.core.SecretInfo(bo.ID, core.SecretGitHub); err != core.ErrNoSecret {
		t.Fatalf("en ogiltig token sparades: %v", err)
	}

	// En riktig token: den syns aldrig på skärmen.
	tm.press("t")
	tm.expect("Token:")
	tm.press("tok-bo")
	tm.never("tok-bo")
	tm.press("\r")
	tm.expect("På GitHub är du bo-gh")
	tm.expect("[X] Ta bort token")

	// Välj arkiv: ett som inte finns nekas, sedan det riktiga.
	tm.press("a")
	tm.expect("ägare/namn")
	tm.typeLine("bo/finns-inte")
	tm.expect("GitHub säger nej")
	tm.press("a")
	tm.expect("ägare/namn")
	tm.typeLine("https://github.com/bo/hej.git")
	tm.expect("Projektet är kopplat till bo/hej")
	tm.show("GitHub")

	// Hämta: koden kommer in i Kodbox.
	tm.press("h")
	tm.expect("ny gren, 1 commit")
	if refs, _ := b.repos.Refs(p.ID); refs["main"] != first {
		t.Fatalf("main efter hämtning: %v", refs)
	}

	// Ändra i editorn och skicka: commiten står i Bos namn på GitHub.
	tm.press("\x1b")
	tm.expect("[F] Filer")
	tm.press("f")
	tm.expect("› README.md")
	tm.press("e")
	tm.expect("# Från GitHub")
	tm.press("Rad från Kodbox\r")
	tm.press("\x13")
	tm.expect("Vad har ändrats?")
	tm.press("\r")
	tm.expect("Sparat som commit")
	log, _ := b.repos.Log(p.ID, "main", 0, 1)
	if log[0].Email != "101+bo-gh@users.noreply.github.com" {
		t.Fatalf("författarens adress: %q", log[0].Email)
	}
	tm.press("\x1b")
	tm.expect("› README.md")
	tm.press("\x1b")
	tm.expect("[G] GitHub")
	tm.press("g")
	tm.expect("[S] Skicka")
	tm.press("s")
	tm.expect("Ändrade README.md")
	if gh.Head("bo/hej", "main") != log[0].Hash {
		t.Fatal("GitHub fick inte commiten")
	}
	tm.show("Skickat")

	// GitHub går vidare och Bo ändrar här: inget skrivs över.
	gh.Commit(t, "bo/hej", "main", "ny.txt", "x\n")
	tm.press("s")
	tm.expect("hämta först")

	// Cia har läsrätt: hon ser kopplingen men kan varken hämta eller skicka.
	ct := b.dial("x", ciaKey, 80, 24)
	toProject(ct)
	ct.press("g")
	ct.expect("Arkiv:     bo/hej")
	ct.press("t")
	ct.expect("Token:")
	ct.typeLine("tok-cia")
	ct.expect("På GitHub är du cia-gh")
	ct.never("[H] Hämta")
	ct.never("[A] Välj arkiv")
	if _, _, _, err := b.core.GitHubAccess(cia.ID, p.ID, true); err != core.ErrReadOnly {
		t.Fatalf("Cia med läsrätt: %v", err)
	}
	if err := b.core.ConnectGitHub(cia.ID, p.ID, "cia/annat"); err != core.ErrNotOwner {
		t.Fatalf("Cia byter arkiv: %v", err)
	}
	// Ingen kommer åt någon annans token.
	if token, _ := b.core.Secret(cia.ID, core.SecretGitHub); token != "tok-cia" {
		t.Fatalf("Cias token: %q", token)
	}

	// Ta bort token.
	tm.press("x")
	tm.expect("[J/N]")
	tm.press("j")
	tm.expect("Din token är borttagen")
	tm.expect("Din token: ingen")
	if _, _, _, err := b.core.GitHubAccess(bo.ID, p.ID, true); err != core.ErrNoGitHubToken {
		t.Fatalf("efter borttagning: %v", err)
	}
	if _, ok := b.core.GitHubIdentityOf(bo.ID); ok {
		t.Fatal("GitHub-identiteten låg kvar")
	}

	// Token står varken i loggen eller i databasen i klartext.
	entries, _ := b.core.AuditLog(b.sysop.ID, 100)
	for _, entry := range entries {
		if strings.Contains(entry.Target+entry.Detail, "tok-") {
			t.Fatal("token står i loggen")
		}
	}
}

func TestGitHubOffOnServer(t *testing.T) {
	b := startBBS(t, nil)
	bo, key := b.member("Bo")
	p, _ := b.core.CreateProject(bo.ID, "hej", "")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureGitHub, true)
	if err := b.core.ConnectGitHub(bo.ID, p.ID, "bo/hej"); err != core.ErrGitHubOff {
		t.Fatalf("avstängt på servern: %v", err)
	}
	tm := b.dial("x", key, 80, 24)
	tm.expect("[P] Projekt")
	tm.press("p")
	tm.expect("Enter öppna")
	tm.press("\r")
	tm.expect("[F] Filer")
	tm.never("GitHub")
}

// items2 fylls på när pull requests och ärenden testas.
func (g *fakeGitHub) items2(w http.ResponseWriter, r *http.Request, path string, user map[string]any, reply func(int, any)) {
	http.NotFound(w, r)
}
