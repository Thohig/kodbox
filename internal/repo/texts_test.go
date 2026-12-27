package repo

import (
	"archive/tar"
	"bytes"
	"io"
	"testing"
	"time"
)

func put(t *testing.T, s *Store, name, text string) {
	t.Helper()
	base := ""
	if f, err := s.File(1, "main", name); err == nil {
		base = f.Hash
	}
	if _, _, err := s.WriteFile(1, Change{Branch: "main", Path: name, Content: text, Base: base,
		Author: "Bo", Email: "bo@kodbox", Message: "x\n", When: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

func TestTextsAndTarWith(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Create(1); err != nil {
		t.Fatal(err)
	}
	unpack := func(unsaved map[string]string, limit int64) (map[string]string, error) {
		var buf bytes.Buffer
		if err := s.TarWith(1, "main", unsaved, &buf, limit); err != nil {
			return nil, err
		}
		got := map[string]string{}
		for r := tar.NewReader(&buf); ; {
			h, err := r.Next()
			if err == io.EOF {
				return got, nil
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, twice := got[h.Name]; twice {
				t.Fatalf("%s finns två gånger", h.Name)
			}
			data, _ := io.ReadAll(r)
			got[h.Name] = string(data)
		}
	}
	// Ett tomt arkiv: bara det osparade kommer med.
	if got, _ := unpack(map[string]string{"ny.go": "n"}, 100); len(got) != 1 || got["ny.go"] != "n" {
		t.Fatalf("tomt arkiv: %v", got)
	}
	put(t, s, "a.go", "a\n")
	put(t, s, "cmd/b.go", "b\n")
	put(t, s, "bild.bin", "\x00\x01")
	got, _ := unpack(map[string]string{"a.go": "ändrad\n", "ny.go": "n"}, 100)
	if len(got) != 4 || got["a.go"] != "ändrad\n" || got["cmd/b.go"] != "b\n" || got["ny.go"] != "n" {
		t.Fatalf("med osparat: %v", got)
	}
	if _, err := unpack(map[string]string{"a.go": "för mycket text"}, 10); err != ErrTooBig {
		t.Fatalf("gränsen: %v", err)
	}

	for range 2 { // andra gången ur minnet
		files, partial, err := s.Texts(1, "main")
		if err != nil || partial || len(files) != 2 || files[0] != (Source{"a.go", "a\n"}) || files[1].Path != "cmd/b.go" {
			t.Fatalf("texterna: %v %v %v", files, partial, err)
		}
	}
	put(t, s, "a.go", "nyare\n")
	if files, _, _ := s.Texts(1, "main"); files[0].Text != "nyare\n" {
		t.Fatalf("efter en ny commit: %v", files)
	}
	s.Delete(1)
	if _, _, err := s.Texts(1, "main"); err == nil {
		t.Fatal("ett borttaget projekt går att läsa")
	}
}

func TestDiff(t *testing.T) {
	old := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
	got := Diff(old, "1\n2\n3\n4\nfem\n6\n7\n8\n9\n10\n11\n")
	want := "@@ -2,9 +2,10 @@\n 2\n 3\n 4\n-5\n+fem\n 6\n 7\n 8\n 9\n 10\n+11\n"
	if got != want {
		t.Fatalf("%s", got)
	}
	if got := Diff(old, old); got != "" {
		t.Fatalf("lika: %q", got)
	}
	if got := Diff("", "a\nb"); got != "@@ -1,0 +1,2 @@\n+a\n+b\n" {
		t.Fatalf("ny fil: %q", got)
	}
}
