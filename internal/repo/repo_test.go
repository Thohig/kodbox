package repo

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// run kör git i dir och ger det som skrevs ut.
func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Åsa", "GIT_AUTHOR_EMAIL=asa@example.org",
		"GIT_COMMITTER_NAME=Åsa", "GIT_COMMITTER_EMAIL=asa@example.org",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	full := filepath.Join(dir, name)
	os.MkdirAll(filepath.Dir(full), 0o755)
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// filled ger ett arkiv med två commits, skickade dit med riktig git.
func filled(t *testing.T) (s *Store, work string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git finns inte på den här datorn")
	}
	s, err := New(filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Create(1); err != nil {
		t.Fatal(err)
	}
	work = t.TempDir()
	run(t, work, "init", "-q", "-b", "main")
	write(t, work, "README.md", "# Hej\n\nå ä ö\n")
	write(t, work, "cmd/main.go", "package main\n\nfunc main() {}\n")
	write(t, work, "bild.bin", "\x00\x01\x02\x03")
	run(t, work, "add", ".")
	run(t, work, "commit", "-q", "-m", "Första versionen\n\nMed en längre förklaring.")
	write(t, work, "cmd/main.go", "package main\n\nfunc main() { println(\"hej\") }\n")
	run(t, work, "commit", "-q", "-am", "Säg hej")
	run(t, work, "push", "-q", s.Path(1), "main")
	return s, work
}

func TestEmptyRepo(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Create(7); err != nil {
		t.Fatal(err)
	}
	if branches, err := s.Branches(7); err != nil || len(branches) != 0 {
		t.Fatalf("grenar i ett tomt arkiv: %v, %v", branches, err)
	}
	if _, err := s.Tree(7, "main", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Tree i ett tomt arkiv: %v", err)
	}
	if _, err := s.Branches(8); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ett arkiv som inte finns: %v", err)
	}
	if size, err := s.Size(7); err != nil || size == 0 {
		t.Fatalf("Size: %d, %v", size, err)
	}
	if err := s.Delete(7); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Path(7)); !os.IsNotExist(err) {
		t.Fatal("arkivet blev kvar på disk")
	}
}

func TestBrowse(t *testing.T) {
	s, _ := filled(t)

	branches, err := s.Branches(1)
	if err != nil || len(branches) != 1 || branches[0] != "main" {
		t.Fatalf("grenar: %v, %v", branches, err)
	}
	root, err := s.Tree(1, "main", "")
	if err != nil || len(root) != 3 || !root[0].Dir || root[0].Name != "cmd" || root[1].Name != "bild.bin" || root[2].Name != "README.md" || root[2].Size != 16 {
		t.Fatalf("roten: %+v, %v", root, err)
	}
	sub, err := s.Tree(1, "main", "cmd/")
	if err != nil || len(sub) != 1 || sub[0].Name != "main.go" {
		t.Fatalf("cmd: %+v, %v", sub, err)
	}
	// Sökvägar kan inte peka ut ur arkivet.
	if up, err := s.Tree(1, "main", "../../.."); err != nil || len(up) != 3 {
		t.Fatalf("../../.. ska vara roten: %+v, %v", up, err)
	}
	if _, err := s.Tree(1, "main", "saknas"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("en mapp som inte finns: %v", err)
	}

	f, err := s.File(1, "main", "README.md")
	if err != nil || f.Text != "# Hej\n\nå ä ö\n" || f.Binary {
		t.Fatalf("README: %+v, %v", f, err)
	}
	if f, err := s.File(1, "main", "bild.bin"); err != nil || !f.Binary || f.Text != "" {
		t.Fatalf("binär fil: %+v, %v", f, err)
	}
	for _, name := range []string{"saknas.txt", "cmd", "", "../../../etc/passwd"} {
		if _, err := s.File(1, "main", name); !errors.Is(err, ErrNotFound) {
			t.Errorf("File(%q): %v", name, err)
		}
	}
}

func TestLogAndShow(t *testing.T) {
	s, _ := filled(t)

	log, err := s.Log(1, "main", 0, 10)
	if err != nil || len(log) != 2 || log[0].Subject != "Säg hej" || log[1].Subject != "Första versionen" || log[0].Author != "Åsa" {
		t.Fatalf("historik: %+v, %v", log, err)
	}
	if !strings.Contains(log[1].Message, "längre förklaring") || len(log[0].Short()) != 7 {
		t.Fatalf("commiten: %+v", log[1])
	}
	if page, _ := s.Log(1, "main", 1, 10); len(page) != 1 || page[0].Hash != log[1].Hash {
		t.Fatalf("skip: %+v", page)
	}

	c, diff, truncated, err := s.Show(1, log[0].Hash)
	if err != nil || truncated || c.Subject != "Säg hej" {
		t.Fatalf("Show: %+v, %v", c, err)
	}
	if !strings.Contains(diff, "-func main() {}") || !strings.Contains(diff, `+func main() { println("hej") }`) {
		t.Fatalf("diffen:\n%s", diff)
	}
	// Den första commiten visas som att allt lades till.
	_, diff, _, err = s.Show(1, log[1].Hash)
	if err != nil || !strings.Contains(diff, "+# Hej") {
		t.Fatalf("första commiten: %v\n%s", err, diff)
	}
	if _, _, _, err := s.Show(1, "main"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Show tar bara en hash: %v", err)
	}
}

func TestNewCommits(t *testing.T) {
	s, work := filled(t)
	log, _ := s.Log(1, "main", 0, 10)

	if n, subject, err := s.NewCommits(1, "", log[0].Hash); err != nil || n != 2 || subject != "Säg hej" {
		t.Fatalf("ny gren: %d %q %v", n, subject, err)
	}
	if n, subject, err := s.NewCommits(1, log[1].Hash, log[0].Hash); err != nil || n != 1 || subject != "Säg hej" {
		t.Fatalf("en ny: %d %q %v", n, subject, err)
	}
	if n, _, err := s.NewCommits(1, log[0].Hash, log[0].Hash); err != nil || n != 0 {
		t.Fatalf("inget nytt: %d %v", n, err)
	}

	// Historia som redan är skickad går inte att skriva över.
	run(t, work, "commit", "-q", "--amend", "-m", "Omskriven")
	cmd := exec.Command("git", "push", "-q", "--force", s.Path(1), "main")
	cmd.Dir = work
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("en tvingad push gick igenom:\n%s", out)
	}
}

func TestSeed(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Create(7); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"README.md": "# Hej\n", "hello.go": "package main\n"}
	if err := s.Seed(7, files, "Kodbox", "Hello, world!\n", time.Now()); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", s.Path(7), "fsck", "--strict").CombinedOutput(); err != nil {
		t.Fatalf("git fsck: %v\n%s", err, out)
	}
	entries, err := s.Tree(7, "main", "")
	if err != nil || len(entries) != 2 {
		t.Fatalf("filer: %+v, %v", entries, err)
	}
	if f, err := s.File(7, "main", "hello.go"); err != nil || f.Text != "package main\n" {
		t.Fatalf("hello.go: %+v, %v", f, err)
	}
	if log, _ := s.Log(7, "main", 0, 5); len(log) != 1 || log[0].Subject != "Hello, world!" {
		t.Fatalf("historik: %+v", log)
	}
	if err := s.Seed(7, files, "Kodbox", "igen", time.Now()); err == nil {
		t.Fatal("Seed skrev över ett arkiv som inte var tomt")
	}
	if err := s.Seed(8, map[string]string{"../x": ""}, "Kodbox", "x", time.Now()); err == nil {
		t.Fatal("Seed godkände ett filnamn med sökväg")
	}
}
