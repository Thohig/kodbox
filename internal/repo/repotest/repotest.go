// Package repotest är en liten Git-server över HTTP för testerna. Den
// står i stället för GitHub: riktiga git-anrop, med en token som
// lösenord.
package repotest

import (
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type Server struct {
	URL  string // utan avslutande snedstreck
	Dir  string // här ligger arkiven, som <ägare>/<namn>.git
	Mux  *http.ServeMux
	read map[string]bool // tokens som bara får läsa
	full map[string]bool
}

// New startar servern. Git-anrop går till /git/<ägare>/<namn>.git.
// Övriga adresser kan testet lägga till i Mux.
func New(t *testing.T) *Server {
	t.Helper()
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("git finns inte")
	}
	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend finns inte")
	}
	s := &Server{Dir: t.TempDir(), Mux: http.NewServeMux(), read: map[string]bool{}, full: map[string]bool{}}
	git := &cgi.Handler{Path: backend, Env: []string{
		"GIT_PROJECT_ROOT=" + s.Dir, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + s.Dir,
	}}
	s.Mux.Handle("/git/", http.StripPrefix("/git", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, token, _ := r.BasicAuth()
		write := strings.Contains(r.URL.RawQuery, "git-receive-pack") || strings.HasSuffix(r.URL.Path, "git-receive-pack")
		switch {
		case !s.read[token] && !s.full[token]:
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "nej", http.StatusUnauthorized)
		case write && !s.full[token]:
			http.Error(w, "nej", http.StatusForbidden)
		default:
			r.Header.Set("Remote-User", "test") // git-http-backend kräver en användare för push
			git.Env = append(git.Env[:4:4], "REMOTE_USER=test")
			git.ServeHTTP(w, r)
		}
	})))
	web := httptest.NewServer(s.Mux)
	t.Cleanup(web.Close)
	s.URL = web.URL
	return s
}

// Allow låter en token läsa, och skriva om write är sant.
func (s *Server) Allow(token string, write bool) {
	if write {
		s.full[token] = true
	} else {
		s.read[token] = true
	}
}

// Repo skapar ett tomt arkiv och ger dess sökväg på disk.
func (s *Server) Repo(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(s.Dir, name+".git")
	run(t, "", "init", "-q", "--bare", "-b", "main", dir)
	run(t, dir, "config", "http.receivepack", "true")
	return dir
}

// Commit lägger en commit med en fil på grenen i arkivet, som om någon
// hade skickat den dit, och ger commitens hash.
func (s *Server) Commit(t *testing.T, name, branch, file, content string) string {
	t.Helper()
	bare := filepath.Join(s.Dir, name+".git")
	work := t.TempDir()
	run(t, "", "clone", "-q", bare, work)
	if out, _ := exec.Command("git", "-C", work, "ls-remote", "--heads", "origin", branch).Output(); len(out) > 0 {
		run(t, work, "checkout", "-q", branch)
	} else {
		run(t, work, "checkout", "-q", "-B", branch)
	}
	if err := os.WriteFile(filepath.Join(work, file), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, work, "add", ".")
	run(t, work, "-c", "user.name=Github", "-c", "user.email=gh@example.com", "commit", "-q", "-m", "Ändrade "+file)
	run(t, work, "push", "-q", "origin", branch)
	return strings.TrimSpace(run(t, work, "rev-parse", "HEAD"))
}

// Head ger grenens commit i arkivet, eller "" om grenen inte finns.
func (s *Server) Head(name, branch string) string {
	out, _ := exec.Command("git", "-C", filepath.Join(s.Dir, name+".git"), "rev-parse", "-q", "--verify", "refs/heads/"+branch).Output()
	return strings.TrimSpace(string(out))
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}
