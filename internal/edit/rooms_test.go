package edit

import (
	"errors"
	"testing"
)

func TestRoomsShareAndDraft(t *testing.T) {
	dir := t.TempDir()
	rs := NewRooms(dir)
	defer rs.Close()
	key := Key{Project: 4, Branch: "main", Path: "a/b.txt"}
	loads := 0
	load := func() (string, string, error) { loads++; return "rad ett\r\nrad två\r\n", "bas1", nil }

	a, restored, err := rs.Open(key, load)
	if err != nil || restored {
		t.Fatal(err, restored)
	}
	b, _, _ := rs.Open(key, load)
	if a != b || loads != 1 {
		t.Fatal("två som öppnar samma fil ska få samma dokument")
	}
	a.Join(1, 1, "Åsa", nil)
	b.Join(2, 2, "Bo", nil)
	if a.Dirty() || len(rs.Drafts(4)) != 0 {
		t.Fatal("ett nyöppnat dokument räknas som ändrat")
	}
	a.Insert(1, "Hej! ")
	if !a.Dirty() || len(rs.Drafts(4)) != 1 {
		t.Fatal("ändringen syns inte som osparad")
	}
	// Windows-radslut sätts tillbaka när texten sparas.
	if text, _ := a.Content(); text != "Hej! rad ett\r\nrad två\r\n" {
		t.Fatalf("innehållet: %q", text)
	}

	// Båda lämnar utan att spara. Utkastet finns kvar, även i ett nytt program.
	rs.Leave(a, 1)
	rs.Leave(b, 2)
	rs2 := NewRooms(dir)
	defer rs2.Close()
	if drafts := rs2.Drafts(4); len(drafts) != 1 || drafts[0] != key {
		t.Fatalf("utkast efter omstart: %v", drafts)
	}
	c, restored, err := rs2.Open(key, func() (string, string, error) { return "", "", errors.New("ska inte läsas") })
	if err != nil || !restored {
		t.Fatal(err, restored)
	}
	c.Join(3, 1, "Åsa", nil)
	if text, _ := c.Content(); text != "Hej! rad ett\r\nrad två\r\n" || c.Base() != "bas1" || !c.Dirty() {
		t.Fatalf("utkastet: %q, bas %q", text, c.Base())
	}
	if got := c.Editors(); len(got) != 1 || got[0] != "Åsa" {
		t.Fatalf("de som ändrat, efter omstart: %v", got)
	}

	// När det är sparat försvinner utkastet.
	_, version := c.Content()
	rs2.MarkSaved(c, version, "bas2")
	if c.Dirty() || len(rs2.Drafts(4)) != 0 || c.Base() != "bas2" || len(c.Editors()) != 0 {
		t.Fatal("dokumentet räknas som osparat efter att det sparats")
	}
	rs2.Leave(c, 3)
	if _, restored, _ := rs2.Open(key, load); restored {
		t.Fatal("utkastet låg kvar efter att det sparats")
	}
}

func TestRoomsResetAndDrop(t *testing.T) {
	rs := NewRooms(t.TempDir())
	defer rs.Close()
	key := Key{Project: 9, Branch: "main", Path: "x"}
	room, _, _ := rs.Open(key, func() (string, string, error) { return "gammalt", "b", nil })
	room.Join(1, 1, "Åsa", nil)
	room.Insert(1, "nytt ")
	rs.Flush()
	rs.Reset(room, "från arkivet", "b2")
	if text, _ := room.Content(); text != "från arkivet" || room.Dirty() || len(rs.Drafts(9)) != 0 {
		t.Fatalf("efter återställning: %q", text)
	}
	room.Insert(1, "x")
	rs.Flush()
	rs.DropProject(9)
	if !room.Gone() || len(rs.Drafts(9)) != 0 {
		t.Fatal("utkast finns kvar efter att projektet tagits bort")
	}
	rs.Leave(room, 1)
	if len(rs.Drafts(9)) != 0 {
		t.Fatal("ett borttaget projekt fick ett nytt utkast när den sista lämnade")
	}
}
