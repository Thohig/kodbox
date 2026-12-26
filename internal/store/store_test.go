package store

import (
	"path/filepath"
	"testing"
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
