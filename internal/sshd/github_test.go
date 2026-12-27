package sshd

import (
	"encoding/json"
	"net/http"
	"strconv"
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

// items2 är ärenden, pull requests och kommentarer.
func (g *fakeGitHub) items2(w http.ResponseWriter, r *http.Request, path string, user map[string]any, reply func(int, any)) {
	rest, ok := strings.CutPrefix(path, "/repos/bo/hej/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	var in map[string]string
	json.NewDecoder(r.Body).Decode(&in)
	parts := strings.Split(rest, "/")
	number := 0
	if len(parts) > 1 {
		number, _ = strconv.Atoi(parts[1])
	}
	find := func(pull bool) map[string]any {
		for _, item := range g.items {
			if item["number"] == number && (item["head"] != nil) == pull {
				return item
			}
		}
		return nil
	}
	list := func(pull bool) []map[string]any {
		out := []map[string]any{}
		for _, item := range g.items {
			if pull && item["head"] == nil {
				continue
			}
			copy := map[string]any{}
			for k, v := range item {
				copy[k] = v
			}
			if !pull && item["head"] != nil {
				copy["pull_request"] = map[string]any{}
			}
			out = append(out, copy)
		}
		return out
	}
	create := func(item map[string]any) {
		item["number"], item["state"], item["user"] = len(g.items)+1, "open", map[string]any{"login": user["login"]}
		item["created_at"] = "2026-12-27T10:00:00Z"
		g.items = append(g.items, item)
		reply(201, item)
	}
	switch {
	case user["login"] == "las-gh" && r.Method == "POST":
		reply(403, map[string]any{"message": "Resource not accessible by personal access token"})
	case rest == "pulls" && r.Method == "GET":
		reply(200, list(true))
	case rest == "issues" && r.Method == "GET":
		reply(200, list(false))
	case rest == "pulls" && r.Method == "POST":
		if g.Head("bo/hej", in["head"]) == "" {
			reply(422, map[string]any{"message": "Validation Failed", "errors": []map[string]any{{"message": "head branch does not exist"}}})
			return
		}
		create(map[string]any{"title": in["title"], "body": in["body"], "head": map[string]any{"ref": in["head"]}, "base": map[string]any{"ref": in["base"]}})
	case rest == "issues" && r.Method == "POST":
		create(map[string]any{"title": in["title"], "body": in["body"]})
	case len(parts) == 2 && r.Method == "GET":
		item := find(parts[0] == "pulls")
		if item == nil {
			http.NotFound(w, r)
			return
		}
		if strings.Contains(r.Header.Get("Accept"), "diff") {
			w.Write([]byte("diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-gammal\n+ny rad \x1b[31mmed styrkod\n"))
			return
		}
		reply(200, item)
	case len(parts) == 3 && parts[2] == "comments" && r.Method == "GET":
		out := g.comments[number]
		if out == nil {
			out = []map[string]any{}
		}
		reply(200, out)
	case len(parts) == 3 && parts[2] == "comments" && r.Method == "POST":
		g.comments[number] = append(g.comments[number], map[string]any{"body": in["body"], "user": map[string]any{"login": user["login"]}, "created_at": "2026-12-27T11:00:00Z"})
		reply(201, map[string]any{})
	default:
		http.NotFound(w, r)
	}
}

func TestGitHubPullsAndIssues(t *testing.T) {
	for _, size := range []struct{ cols, rows int }{{80, 24}, {38, 20}} {
		t.Run(strconv.Itoa(size.cols), func(t *testing.T) {
			b, gh := githubBBS(t)
			bo, boKey := b.member("Bo")
			p, _ := b.core.CreateProject(bo.ID, "hej", "")
			b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureGitHub, true)
			if err := b.core.SetGitHubToken(bo.ID, "tok-bo", core.GitHubIdentity{Login: "bo-gh", UserID: 101}); err != nil {
				t.Fatal(err)
			}
			if err := b.core.ConnectGitHub(bo.ID, p.ID, "bo/hej"); err != nil {
				t.Fatal(err)
			}
			gh.Commit(t, "bo/hej", "main", "a.txt", "gammal\n")
			gh.Commit(t, "bo/hej", "ny-sak", "a.txt", "ny rad\n")
			// Ett ärende från någon annan, med styrkoder i texten.
			gh.items = append(gh.items, map[string]any{"number": 1, "title": "Trasigt \x1b[2Jhär", "body": "Det \x1b]0;hej\x07fungerar inte.\n\nAndra stycket.",
				"state": "open", "user": map[string]any{"login": "främling"}, "created_at": "2026-12-26T09:00:00Z"})

			tm := b.dial("x", boKey, size.cols, size.rows)
			tm.expect("[P] Projekt")
			tm.press("p")
			tm.expect("Enter öppna")
			tm.press("\r")
			tm.expect("[G] GitHub")
			tm.press("g")
			tm.expect("[I] Ärenden")

			// Ärenden: lista, läsa, kommentera, skapa.
			tm.press("i")
			tm.expect("› #1 Trasigt")
			tm.press("\r")
			tm.expect("Andra stycket.")
			tm.expect("fungerar inte")
			tm.show("Ett ärende")
			tm.press("k")
			tm.expect("Din kommentar:")
			tm.typeLine("Jag tittar på det åäö")
			tm.expect("Kommentaren är skickad")
			tm.expect("bo-gh")
			tm.press("\x1b")
			tm.expect("› #1 Trasigt")
			tm.press("n")
			tm.expect("Rubrik på ärendet:")
			tm.typeLine("Nytt från Kodbox")
			tm.expect("Beskrivning")
			tm.typeLine("")
			tm.expect("Ärende #2 är skapat")
			tm.press("\x1b")
			tm.expect("› #1 Trasigt")
			tm.expect("#2 Nytt från Kodbox")
			tm.press("\x1b")
			tm.expect("[P] Pull requests")

			// Pull requests: en gren som inte finns på GitHub nekas med GitHubs förklaring.
			tm.press("p")
			tm.expect("Här finns inga öppna")
			tm.press("n")
			tm.expect("Från vilken gren?")
			tm.typeLine("saknas")
			tm.expect("Till vilken gren?")
			tm.typeLine("")
			tm.expect("Rubrik:")
			tm.typeLine("Prov")
			tm.expect("Beskrivning")
			tm.typeLine("")
			tm.expect("GitHub godtog inte uppgifterna")
			tm.press("n")
			tm.expect("Från vilken gren?")
			tm.typeLine("ny-sak")
			tm.expect("Till vilken gren?")
			tm.typeLine("")
			tm.expect("Rubrik:")
			tm.typeLine("En ny sak")
			tm.expect("Beskrivning")
			tm.typeLine("Så här")
			tm.expect("Pull request #3 är skapad")
			tm.expect("ny-sak → main")
			tm.press("d")
			tm.expect("+ny rad")
			tm.never("\x1b[31m")
			tm.show("Ändringarna")
			tm.press("\x1b")
			tm.expect("#3 En ny sak")
			tm.press("\x1b")
			tm.expect("› #3 En ny sak")
			// Pull requesten räknas inte som ett ärende.
			tm.press("\x1b")
			tm.expect("[I] Ärenden")
			tm.press("i")
			tm.expect("#2 Nytt från Kodbox")
			tm.never("#3 En ny sak")
		})
	}
}
