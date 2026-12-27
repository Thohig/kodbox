package files

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestUploadCommitAndAbort(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Bitarna kommer i fel ordning, som från en sftp-klient.
	up, _ := s.Create(20)
	up.WriteAt([]byte("världen"), 3)
	up.WriteAt([]byte("hej"), 0)
	blob, size, sum, err := up.Commit()
	if err != nil || size != int64(len("hejvärlden")) {
		t.Fatalf("commit: %d, %v", size, err)
	}
	if len(sum) != 64 || len(blob) != 32 {
		t.Fatalf("summa %q, namn %q", sum, blob)
	}
	f, err := s.Open(blob)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(f)
	f.Close()
	if !bytes.Equal(got, []byte("hejvärlden")) {
		t.Fatalf("innehållet = %q", got)
	}

	// Över gränsen: inget sparas.
	up, _ = s.Create(4)
	if _, err := up.WriteAt([]byte("12345"), 0); err != ErrTooBig {
		t.Fatalf("över gränsen: %v", err)
	}
	if _, _, _, err := up.Commit(); err != ErrTooBig {
		t.Fatalf("commit efter för stor bit: %v", err)
	}
	// Avbruten: inget sparas. En kvarglömd städas av Sweep.
	up, _ = s.Create(100)
	up.WriteAt([]byte("halv"), 0)
	up.Abort()
	s.Create(100)
	if left, _ := filepath.Glob(filepath.Join(dir, "tmp-*")); len(left) != 1 {
		t.Fatalf("tillfälliga filer före städning: %v", left)
	}
	s.Sweep()
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != blob {
		t.Fatalf("kvar i mappen: %v", entries)
	}

	// Bara lagringens egna namn går att öppna.
	for _, bad := range []string{"", "../kodbox.db", "tmp-" + blob, blob + "/x", "zz" + blob[2:]} {
		if f, err := s.Open(bad); err == nil {
			f.Close()
			t.Fatalf("%q gick att öppna", bad)
		}
	}
	if err := s.Delete(blob); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(blob); err != nil {
		t.Fatalf("ta bort två gånger: %v", err)
	}
}
