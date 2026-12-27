package sshd

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"

	"kodbox/internal/core"
)

// gitUser är ett konto med nyckeln sparad i en fil, så att riktiga
// ssh- och git-klienter kan använda den.
type gitUser struct {
	account core.Account
	keyFile string
	b       *bbs
}

func (b *bbs) gitUser(name string) gitUser {
	b.t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.t.Fatal(err)
	}
	block, err := gossh.MarshalPrivateKey(priv, "")
	if err != nil {
		b.t.Fatal(err)
	}
	file := filepath.Join(b.t.TempDir(), "id")
	if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
		b.t.Fatal(err)
	}
	sshPub, _ := gossh.NewPublicKey(pub)
	u := gitUser{keyFile: file, b: b}
	if name != "" {
		code, _ := b.core.CreateInvite(b.sysop.ID)
		if u.account, err = b.core.Register(code, name, sshPub); err != nil {
			b.t.Fatal(err)
		}
	}
	return u
}

func (u gitUser) sshArgs() []string {
	_, port, _ := net.SplitHostPort(u.b.addr)
	return []string{"-F", "/dev/null", "-p", port, "-i", u.keyFile, "-o", "IdentitiesOnly=yes",
		"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR"}
}

// git kör en riktig git-klient mot servern, i mappen dir.
func (u gitUser) git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_SSH_COMMAND=ssh "+strings.Join(u.sshArgs(), " "),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME="+u.account.Name, "GIT_AUTHOR_EMAIL=test@example.org",
		"GIT_COMMITTER_NAME="+u.account.Name, "GIT_COMMITTER_EMAIL=test@example.org")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (u gitUser) url(project string) string { return "ssh://127.0.0.1/" + project }

func testGitOverSSH(t *testing.T, b *bbs) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git finns inte här")
	}
	bo, cia, dan, stranger := b.gitUser("Bo"), b.gitUser("Cia"), b.gitUser("Dan"), b.gitUser("")
	p, err := b.core.CreateProject(bo.account.ID, "hej", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.core.AddProjectMember(bo.account.ID, p.ID, "Cia", core.ProjectRead); err != nil {
		t.Fatal(err)
	}
	must := func(out string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return out
	}
	refused := func(what, want string, out string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s gick igenom:\n%s", what, out)
		}
		if !strings.Contains(out, want) {
			t.Fatalf("%s: väntade %q i svaret:\n%s", what, want, out)
		}
	}

	// Bo skickar kod. Cia sitter på huvudmenyn och ser det direkt.
	ciaTerm := b.dial("x", b.signerOf(t, cia), 80, 24)
	ciaTerm.expect("Sedan sist")
	work := t.TempDir()
	must(bo.git(work, "init", "-q", "-b", "main"))
	os.WriteFile(filepath.Join(work, "hej.txt"), []byte("Hej från Bo\n"), 0o644)
	must(bo.git(work, "add", "."))
	must(bo.git(work, "commit", "-q", "-m", "Första hälsningen"))
	must(bo.git(work, "push", "-q", bo.url("hej"), "main"))
	ciaTerm.expect("Bo skickade 1 commit till main: Första hälsningen")

	// Cia hämtar, med och utan .git i adressen, men får inte skicka.
	clone := filepath.Join(t.TempDir(), "klon")
	must(cia.git("", "clone", "-q", cia.url("hej.git"), clone))
	if data, _ := os.ReadFile(filepath.Join(clone, "hej.txt")); string(data) != "Hej från Bo\n" {
		t.Fatalf("klonen innehåller %q", data)
	}
	os.WriteFile(filepath.Join(clone, "cia.txt"), []byte("x\n"), 0o644)
	must(cia.git(clone, "add", "."))
	must(cia.git(clone, "commit", "-q", "-m", "Cias ändring"))
	out, err := cia.git(clone, "push", "origin", "main")
	refused("push med läsrätt", "bara läsrätt", out, err)

	// Dan är inte med, och får samma svar som för ett projekt som inte finns.
	out, err = dan.git("", "clone", dan.url("hej"), filepath.Join(t.TempDir(), "a"))
	refused("clone utan medlemskap", "hittar inget projekt hej", out, err)
	out, err = dan.git("", "clone", dan.url("finns-inte"), filepath.Join(t.TempDir(), "b"))
	refused("clone av okänt projekt", "hittar inget projekt finns-inte", out, err)
	out, err = stranger.git("", "clone", stranger.url("hej"), filepath.Join(t.TempDir(), "c"))
	refused("clone med okänd nyckel", "okänd nyckel", out, err)

	// Historia får inte skrivas över och grenar inte tas bort.
	must(bo.git(work, "commit", "-q", "--amend", "-m", "Omskriven"))
	out, err = bo.git(work, "push", "--force", bo.url("hej"), "main")
	refused("tvingad push", "", out, err)
	out, err = bo.git(work, "push", bo.url("hej"), ":main")
	refused("borttagning av gren", "", out, err)
	log, _ := b.repos.Log(p.ID, "main", 0, 10)
	if len(log) != 1 || log[0].Subject != "Första hälsningen" {
		t.Fatalf("historiken ändrades: %+v", log)
	}

	// Ett avstängt konto kommer inte åt koden.
	if err := b.core.DisableAccount(b.sysop.ID, cia.account.ID, ""); err != nil {
		t.Fatal(err)
	}
	out, err = cia.git(clone, "fetch")
	refused("fetch med avstängt konto", "avstängt", out, err)

	// Inget annat än de två git-kommandona körs, och inga sökvägar.
	for _, command := range []string{"id", "git-upload-pack /etc", "git-upload-pack ../1.git", "git-upload-archive hej",
		"git-receive-pack hej; id", "git-upload-pack hej extra", "git-upload-pack --upload-pack=id hej"} {
		args := append(bo.sshArgs(), "-T", "127.0.0.1", command)
		out, err := exec.Command("ssh", args...).CombinedOutput()
		if err == nil || strings.Contains(string(out), "uid=") {
			t.Fatalf("%q gick igenom:\n%s", command, out)
		}
	}
}

// signerOf läser tillbaka nyckeln ur filen, för att ringa upp med den.
func (b *bbs) signerOf(t *testing.T, u gitUser) gossh.Signer {
	t.Helper()
	data, err := os.ReadFile(u.keyFile)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.ParsePrivateKey(data)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func TestGitOverSSH(t *testing.T)               { testGitOverSSH(t, startBBS(t, nil)) }
func TestGitOverSSHThroughGateway(t *testing.T) { testGitOverSSH(t, startSplitBBS(t, nil)) }

func TestParseGit(t *testing.T) {
	// Testas här genom SSH-servern ovan; det här är bara de rena fallen.
	for _, c := range []struct {
		command string
		ok      bool
	}{
		{"git-upload-pack hej", true}, {"git-receive-pack /hej.git", true}, {"git upload-pack hej", true},
		{"git-upload-pack", false}, {"git-upload-pack a/b", false},
		{"git-upload-pack ..", false}, {"sh hej", false}, {"git-upload-pack -h", false},
	} {
		if _, _, ok := parseGitForTest(strings.Fields(c.command)); ok != c.ok {
			t.Errorf("%q: ok=%v, väntade %v", c.command, ok, c.ok)
		}
	}
}
