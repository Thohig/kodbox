package core

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBoard(t *testing.T) {
	f := newFixture(t)
	bo, _ := f.member("Bo")
	cia, _ := f.member("Cia")
	if _, err := f.CreateChannel(f.sysop.ID, "allmänt", ""); err != nil && !errors.Is(err, ErrNameTaken) && !errors.Is(err, ErrBadName) {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, target error) {
		t.Helper()
		if !errors.Is(err, target) {
			t.Fatalf("fel = %v, ville ha %v", err, target)
		}
	}
	titles := func(id int64) string {
		list, err := f.Notes(id)
		must(err)
		var s []string
		for _, n := range list {
			s = append(s, n.Title)
		}
		return strings.Join(s, ",")
	}

	// Rubriken krävs, och styrkoder rensas.
	_, err := f.CreateNote(bo.ID, " ", "text")
	want(err, ErrNoteTitle)
	_, err = f.CreateNote(bo.ID, strings.Repeat("å", NoteTitleMax+1), "")
	want(err, ErrNoteTitle)
	_, err = f.CreateNote(bo.ID, "x", strings.Repeat("å", NoteBodyMax+1))
	want(err, ErrNoteLong)
	posted := len(f.rec.posted)
	a, err := f.CreateNote(bo.ID, "Vandra\x1b[31m?", "Ikväll\nklockan åtta")
	must(err)
	if strings.Contains(a.Title, "\x1b") || a.Body != "Ikväll\nklockan åtta" {
		t.Fatalf("lappen = %+v", a)
	}
	if n := len(f.rec.posted); n != posted+1 || !strings.Contains(f.rec.posted[n-1].Body, "anslagstavlan: "+a.Title) {
		t.Fatalf("ingen rad i chatten: %+v", f.rec.posted)
	}

	// Oläst för andra, inte för den som skrev.
	unread := func(id int64) int {
		list, err := f.NewNotes(id, 10)
		must(err)
		return len(list)
	}
	if unread(bo.ID) != 0 || unread(cia.ID) != 1 {
		t.Fatalf("oläst: Bo %d, Cia %d", unread(bo.ID), unread(cia.ID))
	}
	must(f.MarkNoteRead(cia.ID, a.ID, 0))
	if unread(cia.ID) != 0 {
		t.Fatal("lappen är oläst efter läsning")
	}
	f.clock = f.clock.Add(time.Minute)
	r, err := f.AddReply(cia.ID, a.ID, "jag är med")
	must(err)
	_, err = f.AddReply(cia.ID, a.ID, " \n ")
	want(err, ErrNoteEmpty)
	_, err = f.AddReply(cia.ID, 999, "hej")
	want(err, ErrNotFound)
	if unread(bo.ID) != 1 || unread(cia.ID) != 0 {
		t.Fatal("svaret ska vara oläst för Bo men inte för Cia")
	}

	// Ordningen: senaste svaret överst, och fästa före allt.
	f.clock = f.clock.Add(time.Minute)
	b, err := f.CreateNote(cia.ID, "B", "")
	must(err)
	if got := titles(bo.ID); !strings.HasPrefix(got, "B,") {
		t.Fatalf("ordning %s", got)
	}
	want(f.PinNote(bo.ID, a.ID, true), ErrForbidden)
	must(f.PinNote(f.sysop.ID, a.ID, true))
	if got := titles(bo.ID); !strings.HasSuffix(got, ",B") {
		t.Fatalf("ordning med fäst %s", got)
	}
	for _, title := range []string{"C", "D"} {
		n, err := f.CreateNote(cia.ID, title, "")
		must(err)
		must(f.PinNote(f.sysop.ID, n.ID, true))
	}
	want(f.PinNote(f.sysop.ID, b.ID, true), ErrTooManyPins)
	must(f.PinNote(f.sysop.ID, a.ID, false))

	// Bara den som skrev får ändra. Sysop får ta bort, och det loggas.
	want(f.EditNote(cia.ID, a.ID, "x", ""), ErrNotYours)
	want(f.EditNote(f.sysop.ID, a.ID, "x", ""), ErrNotYours)
	want(f.EditReply(bo.ID, r.ID, "x"), ErrNotYours)
	must(f.EditNote(bo.ID, a.ID, "Vandra i morgon", "text"))
	must(f.EditReply(cia.ID, r.ID, "inte med"))
	n, replies, err := f.Note(bo.ID, a.ID)
	must(err)
	if n.Title != "Vandra i morgon" || !n.Edited || len(replies) != 1 || !replies[0].Edited || replies[0].Body != "inte med" {
		t.Fatalf("%+v %+v", n, replies)
	}
	want(f.DeleteReply(bo.ID, r.ID), ErrForbidden)
	want(f.DeleteNote(bo.ID, b.ID), ErrForbidden)

	// Gamla lappar flyttas, går att söka fram och kommer tillbaka med ett svar.
	f.clock = f.clock.Add(noteAge + time.Hour)
	if got := titles(bo.ID); strings.Contains(got, "Vandra") || !strings.Contains(got, "C") {
		t.Fatalf("efter lång tid: %s", got)
	}
	old, err := f.OldNotes(bo.ID, 10)
	must(err)
	found, err := f.SearchNotes(bo.ID, "INTE MED", 10)
	must(err)
	if len(old) != 2 || len(found) != 1 || found[0].ID != a.ID {
		t.Fatalf("gamla %d, funna %+v", len(old), found)
	}
	if wild, _ := f.SearchNotes(bo.ID, "%", 10); len(wild) != 0 {
		t.Fatal("procent i sökningen matchar allt")
	}
	_, err = f.AddReply(bo.ID, a.ID, "nu då?")
	must(err)
	if !strings.Contains(titles(bo.ID), "Vandra") {
		t.Fatal("lappen kom inte tillbaka")
	}

	// Utan funktionen: läsa och ta bort sitt eget, men inte skriva.
	must(f.SetFeature(f.sysop.ID, bo.ID, FeatureBoard, false))
	_, err = f.CreateNote(bo.ID, "x", "")
	want(err, ErrFeatureOff)
	_, err = f.AddReply(bo.ID, a.ID, "x")
	want(err, ErrFeatureOff)
	want(f.EditNote(bo.ID, a.ID, "x", ""), ErrFeatureOff)
	titles(bo.ID)

	must(f.DeleteReply(f.sysop.ID, r.ID))
	must(f.DeleteNote(f.sysop.ID, a.ID))
	if _, _, err := f.Note(bo.ID, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("lappen finns kvar: %v", err)
	}
	log, _ := f.AuditLog(f.sysop.ID, 2)
	if log[0].Action != "note.delete" || log[1].Action != "reply.delete" {
		t.Fatalf("loggen = %+v", log)
	}
}

// TestBoardNewMember: lappar från före kontot räknas inte som nya.
func TestBoardNewMember(t *testing.T) {
	f := newFixture(t)
	if _, err := f.CreateNote(f.sysop.ID, "Gammal", ""); err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(time.Hour)
	bo, _ := f.member("Bo")
	if list, err := f.NewNotes(bo.ID, 10); err != nil || len(list) != 0 {
		t.Fatalf("%v %v", list, err)
	}
}
