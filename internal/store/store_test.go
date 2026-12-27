package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMigrateIsRepeatable(t *testing.T) {
	db, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("andra körningen: %v", err)
	}
	v, err := Version(db)
	if err != nil || v < 1 {
		t.Fatalf("version = %d, %v", v, err)
	}
	var name string
	if err := db.QueryRow(`SELECT name FROM channels`).Scan(&name); err != nil || name != "allmänt" {
		t.Fatalf("startkanal = %q, %v", name, err)
	}
}

func TestBackup(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "kodbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dest := filepath.Join(dir, "kopia.db")
	if err := Backup(db, dest); err != nil {
		t.Fatal(err)
	}
	if err := Backup(db, dest); err == nil {
		t.Fatal("backup skrev över en befintlig fil")
	}

	copyDB, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	var n int
	if err := copyDB.QueryRow(`SELECT COUNT(*) FROM channels`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("kanaler i kopian = %d, %v", n, err)
	}
}

func TestArchiveDirAndPrune(t *testing.T) {
	src := filepath.Join(t.TempDir(), "projects")
	for name, content := range map[string]string{"1.git/HEAD": "ref: refs/heads/main\n", "1.git/refs/heads/main": "abc\n", "1.git/objects/ab/cd": "objekt"} {
		os.MkdirAll(filepath.Dir(filepath.Join(src, name)), 0o755)
		os.WriteFile(filepath.Join(src, name), []byte(content), 0o644)
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "kodbox-20261227-030000-projects.tar.gz")
	if err := ArchiveDir(src, dest); err != nil {
		t.Fatal(err)
	}
	if err := ArchiveDir(src, dest); err == nil {
		t.Fatal("skrev över en befintlig backup")
	}
	out, err := exec.Command("tar", "tzf", dest).CombinedOutput()
	if err != nil {
		t.Fatalf("tar: %v\n%s", err, out)
	}
	names := strings.Fields(string(out))
	if len(names) != 3 || names[2] != "projects/1.git/objects/ab/cd" {
		t.Fatalf("innehållet, med objekten sist: %v", names)
	}
	// En mapp som saknas ger ett tomt men giltigt arkiv.
	if err := ArchiveDir(filepath.Join(src, "saknas"), filepath.Join(dir, "kodbox-20261227-030001-projects.tar.gz")); err != nil {
		t.Fatal(err)
	}

	os.WriteFile(filepath.Join(dir, "kodbox-20261201-030000.db"), nil, 0o600)
	os.WriteFile(filepath.Join(dir, "fore-projekt.db"), nil, 0o600) // inte Kodbox egen, ska vara kvar
	now := time.Date(2026, 12, 28, 3, 0, 0, 0, time.Local)
	n, err := Prune(dir, 14*24*time.Hour, now)
	if err != nil || n != 1 {
		t.Fatalf("Prune tog bort %d, %v", n, err)
	}
	for _, keep := range []string{"fore-projekt.db", "kodbox-20261227-030000-projects.tar.gz"} {
		if _, err := os.Stat(filepath.Join(dir, keep)); err != nil {
			t.Fatalf("%s togs bort", keep)
		}
	}
}
