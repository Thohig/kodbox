package core

import (
	"strings"
	"testing"
)

// blobRecorder samlar innehåll som core ber lagringen ta bort.
type blobRecorder struct{ deleted []string }

func (b *blobRecorder) Delete(blob string) error {
	b.deleted = append(b.deleted, blob)
	return nil
}

func filesFixture(t *testing.T) (*fixture, *blobRecorder) {
	f := newFixture(t)
	blobs := &blobRecorder{}
	f.Core.opts.Files = FileLimits{Enabled: true, MaxFile: 1000, PerAccount: 1500, Total: 4000}
	f.Core.opts.Blobs = blobs
	return f, blobs
}

func TestFileAreasAndUploads(t *testing.T) {
	f, blobs := filesFixture(t)
	bo, _ := f.member("Bo")
	cia, _ := f.member("Cia")

	// Avstängt på servern: inget går.
	f.Core.opts.Files.Enabled = false
	if _, err := f.FileAreas(bo.ID); err != ErrFilesOff {
		t.Fatalf("avstängt: %v", err)
	}
	if _, err := f.CreateFileArea(f.sysop.ID, "verktyg", ""); err != ErrFilesOff {
		t.Fatalf("avstängt, skapa area: %v", err)
	}
	f.Core.opts.Files.Enabled = true

	// Bara sysop skapar areor, och namnet är snävt.
	if _, err := f.CreateFileArea(bo.ID, "verktyg", ""); err != ErrForbidden {
		t.Fatalf("medlem skapade en area: %v", err)
	}
	for _, bad := range []string{"", "a", "Med Blank", "../x", ProjectAreas} {
		if _, err := f.CreateFileArea(f.sysop.ID, bad, ""); err != ErrBadAreaName {
			t.Fatalf("namnet %q: %v", bad, err)
		}
	}
	area, err := f.CreateFileArea(f.sysop.ID, "Verktyg", "Små program\x1b[31m")
	if err != nil {
		t.Fatal(err)
	}
	if area.Name != "verktyg" || strings.Contains(area.Description, "\x1b") {
		t.Fatalf("arean: %+v", area)
	}
	if _, err := f.CreateFileArea(f.sysop.ID, "verktyg", ""); err != ErrNameTaken {
		t.Fatalf("samma namn igen: %v", err)
	}

	// Alla ser arean, men uppladdning är av tills sysop slår på den.
	areas, err := f.FileAreas(bo.ID)
	if err != nil || len(areas) != 1 || areas[0].CanUpload || areas[0].CanManage {
		t.Fatalf("Bos areor: %+v, %v", areas, err)
	}
	if _, err := f.UploadRoom(bo.ID, area.ID, "a.zip"); err != ErrFeatureOff {
		t.Fatalf("utan funktionen: %v", err)
	}
	if _, err := f.AddFile(bo.ID, area.ID, "a.zip", "blob-a", 10, "sum"); err != ErrFeatureOff {
		t.Fatalf("utan funktionen, AddFile: %v", err)
	}
	f.SetFeature(f.sysop.ID, bo.ID, FeatureUpload, true)

	// Filnamn som kunde peka fel eller gömma filen godkänns inte.
	for _, bad := range []string{"", ".dold", "a/b", `a\b`, "..", "x\x1b[2J", strings.Repeat("x", 81)} {
		if _, err := f.UploadRoom(bo.ID, area.ID, bad); err != ErrBadFileName {
			t.Fatalf("filnamnet %q: %v", bad, err)
		}
	}
	// å skrivet som a plus ring, som en Mac skickar det, är samma namn.
	if _, err := f.UploadRoom(bo.ID, area.ID, "ra\u030aka.txt"); err != nil {
		t.Fatalf("filnamn i NFD: %v", err)
	}
	if room, err := f.UploadRoom(bo.ID, area.ID, "a.zip"); err != nil || room != 1000 {
		t.Fatalf("utrymme = %d, %v", room, err)
	}
	if _, err := f.AddFile(bo.ID, area.ID, "tom.txt", "blob-0", 0, "sum"); err != ErrEmptyFile {
		t.Fatalf("tom fil: %v", err)
	}
	if _, err := f.AddFile(bo.ID, area.ID, "stor.zip", "blob-x", 1001, "sum"); err != ErrFileTooBig {
		t.Fatalf("för stor fil: %v", err)
	}
	file, err := f.AddFile(bo.ID, area.ID, "Hej.zip", "blob-a", 900, "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if !file.Approved || file.Path() != "/verktyg/Hej.zip" || file.Uploader != "Bo" {
		t.Fatalf("filen: %+v", file)
	}
	// Det berättas i den vanliga kanalen, för alla.
	if n := len(f.rec.posted); n != 1 || f.rec.posted[0].Body != "⬆ laddade upp Hej.zip (900 B) i filarkivet, verktyg" ||
		f.rec.posted[0].ChannelID != f.general() || f.rec.audiences[0] != nil {
		t.Fatalf("raden i kanalen: %+v %v", f.rec.posted, f.rec.audiences)
	}
	// Samma namn går inte igen, inte heller med annat skiftläge.
	if _, err := f.UploadRoom(bo.ID, area.ID, "hej.ZIP"); err != ErrFileExists {
		t.Fatalf("samma namn: %v", err)
	}

	// Kontots utrymme: 1500, varav 900 är använt.
	if room, _ := f.UploadRoom(bo.ID, area.ID, "b.zip"); room != 600 {
		t.Fatalf("utrymme kvar = %d", room)
	}
	if _, err := f.AddFile(bo.ID, area.ID, "b.zip", "blob-b", 700, "sum"); err != ErrFileQuota {
		t.Fatalf("över kontots utrymme: %v", err)
	}
	if _, err := f.AddFile(bo.ID, area.ID, "b.zip", "blob-b", 600, "sum"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.UploadRoom(bo.ID, area.ID, "c.zip"); err != ErrFileQuota {
		t.Fatalf("fullt konto: %v", err)
	}
	if used, allowed, err := f.FileUsage(bo.ID); err != nil || used != 1500 || allowed != 1500 {
		t.Fatalf("använt = %d av %d, %v", used, allowed, err)
	}

	// Hämtningar räknas, och alla får hämta.
	if got, err := f.FetchFile(cia.ID, file.ID); err != nil || got.Downloads != 1 || got.Blob != "blob-a" {
		t.Fatalf("hämtning: %+v, %v", got, err)
	}
	if got, _ := f.FileByName(cia.ID, area.ID, "hej.zip"); got.ID != file.ID || got.Downloads != 1 {
		t.Fatalf("på namn: %+v", got)
	}

	// Beskrivningen sätts av uppladdaren eller sysop, inte av andra.
	if err := f.SetFileDescription(cia.ID, file.ID, "kapad"); err != ErrForbidden {
		t.Fatalf("någon annan beskrev filen: %v", err)
	}
	if err := f.SetFileDescription(bo.ID, file.ID, "  Ett litet program.\nTvå rader\x1b[0m.  "); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.File(cia.ID, file.ID); got.Description != "Ett litet program.\nTvå rader[0m." {
		t.Fatalf("beskrivningen = %q", got.Description)
	}
	if err := f.SetFileDescription(bo.ID, file.ID, strings.Repeat("x", 2001)); err != ErrTooLong {
		t.Fatalf("för lång beskrivning: %v", err)
	}

	// Sökning på namn och beskrivning.
	if got, _ := f.SearchFiles(cia.ID, "litet", 10); len(got) != 1 || got[0].ID != file.ID {
		t.Fatalf("sökning på beskrivning: %+v", got)
	}
	if got, _ := f.SearchFiles(cia.ID, ".zip", 10); len(got) != 2 {
		t.Fatalf("sökning på namn: %+v", got)
	}
	if got, _ := f.SearchFiles(cia.ID, "%", 10); len(got) != 0 {
		t.Fatalf("procenttecknet är inget jokertecken: %+v", got)
	}

	// Nytt sedan sist: andras filer, tills man har tittat.
	if got, _ := f.NewFiles(cia.ID, 10); len(got) != 2 {
		t.Fatalf("nytt för Cia: %+v", got)
	}
	if got, _ := f.NewFiles(bo.ID, 10); len(got) != 0 {
		t.Fatalf("egna filer räknades som nya: %+v", got)
	}
	f.MarkFilesSeen(cia.ID, file.ID+1)
	f.MarkFilesSeen(cia.ID, file.ID) // flyttas aldrig bakåt
	if got, _ := f.NewFiles(cia.ID, 10); len(got) != 0 {
		t.Fatalf("nytt efter att ha tittat: %+v", got)
	}

	// Ta bort: inte andra medlemmar, men uppladdaren och sysop. En area
	// med filer går inte att ta bort.
	if err := f.DeleteFile(cia.ID, file.ID); err != ErrForbidden {
		t.Fatalf("någon annan tog bort filen: %v", err)
	}
	if err := f.DeleteFileArea(f.sysop.ID, area.ID); err != ErrAreaNotEmpty {
		t.Fatalf("area med filer: %v", err)
	}
	if err := f.DeleteFile(bo.ID, file.ID); err != nil {
		t.Fatal(err)
	}
	second, _ := f.FileByName(bo.ID, area.ID, "b.zip")
	if err := f.DeleteFile(f.sysop.ID, second.ID); err != nil {
		t.Fatal(err)
	}
	if len(blobs.deleted) != 2 || blobs.deleted[0] != "blob-a" || blobs.deleted[1] != "blob-b" {
		t.Fatalf("innehåll som togs bort: %v", blobs.deleted)
	}
	if _, err := f.File(bo.ID, file.ID); err != ErrNotFound {
		t.Fatalf("filen finns kvar: %v", err)
	}
	if err := f.DeleteFileArea(bo.ID, area.ID); err != ErrForbidden {
		t.Fatalf("medlem tog bort arean: %v", err)
	}
	if err := f.DeleteFileArea(f.sysop.ID, area.ID); err != nil {
		t.Fatal(err)
	}

	// Ett avstängt konto kommer inte åt något.
	f.DisableAccount(f.sysop.ID, bo.ID, "")
	if _, err := f.FileAreas(bo.ID); err != ErrDisabled {
		t.Fatalf("avstängt konto: %v", err)
	}
}

func TestFilesWaitingForApproval(t *testing.T) {
	f, _ := filesFixture(t)
	f.Core.opts.Files.Approve = true
	bo, _ := f.member("Bo")
	cia, _ := f.member("Cia")
	f.SetFeature(f.sysop.ID, bo.ID, FeatureUpload, true)
	f.SetFeature(f.sysop.ID, f.sysop.ID, FeatureUpload, true) // även sysop behöver funktionen
	area, _ := f.CreateFileArea(f.sysop.ID, "texter", "")

	file, err := f.AddFile(bo.ID, area.ID, "a.txt", "blob-a", 10, "sum")
	if err != nil || file.Approved {
		t.Fatalf("filen: %+v, %v", file, err)
	}
	if len(f.rec.posted) != 0 {
		t.Fatalf("en väntande fil berättades i kanalen: %+v", f.rec.posted)
	}
	// Uppladdaren och sysop ser den, andra inte: varken i listan, på
	// namn, i sökningen, bland nyheterna eller för hämtning.
	if got, _ := f.Files(bo.ID, area.ID); len(got) != 1 {
		t.Fatalf("uppladdaren ser inte sin fil: %+v", got)
	}
	if got, _ := f.Files(f.sysop.ID, area.ID); len(got) != 1 {
		t.Fatalf("sysop ser inte filen: %+v", got)
	}
	if got, _ := f.Files(cia.ID, area.ID); len(got) != 0 {
		t.Fatalf("andra ser en väntande fil: %+v", got)
	}
	if areas, _ := f.FileAreas(cia.ID); areas[0].Files != 0 {
		t.Fatalf("väntande fil räknades för andra: %+v", areas)
	}
	if _, err := f.FetchFile(cia.ID, file.ID); err != ErrNotFound {
		t.Fatalf("andra hämtade en väntande fil: %v", err)
	}
	if got, _ := f.SearchFiles(cia.ID, "a.txt", 10); len(got) != 0 {
		t.Fatalf("sökningen visade en väntande fil: %+v", got)
	}
	if got, _ := f.NewFiles(cia.ID, 10); len(got) != 0 {
		t.Fatalf("väntande fil bland nyheterna: %+v", got)
	}
	// Namnet är ändå upptaget.
	if _, err := f.UploadRoom(f.sysop.ID, area.ID, "a.txt"); err != ErrFileExists {
		t.Fatalf("samma namn som en väntande fil: %v", err)
	}

	if err := f.ApproveFile(bo.ID, file.ID); err != ErrForbidden {
		t.Fatalf("uppladdaren godkände själv: %v", err)
	}
	if err := f.ApproveFile(f.sysop.ID, file.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.rec.posted) != 1 || f.rec.posted[0].Author != "Bo" {
		t.Fatalf("raden i kanalen efter godkännandet: %+v", f.rec.posted)
	}
	f.ApproveFile(f.sysop.ID, file.ID) // en gång till gör inget
	if len(f.rec.posted) != 1 {
		t.Fatalf("godkänd två gånger gav två rader")
	}
	if got, _ := f.Files(cia.ID, area.ID); len(got) != 1 || !got[0].Approved {
		t.Fatalf("efter godkännandet: %+v", got)
	}

	// Sysops egna filer väntar inte.
	if own, err := f.AddFile(f.sysop.ID, area.ID, "b.txt", "blob-b", 10, "sum"); err != nil || !own.Approved {
		t.Fatalf("sysops fil: %+v, %v", own, err)
	}
}

func TestProjectFileArea(t *testing.T) {
	f, blobs := filesFixture(t)
	f.Core.opts.Files.Approve = true // gäller inte projektens areor
	bo, _ := f.member("Bo")          // ägare
	cia, _ := f.member("Cia")        // skrivrätt
	dan, _ := f.member("Dan")        // läsrätt
	eva, _ := f.member("Eva")        // inte med
	for _, a := range []Account{bo, cia, dan, eva} {
		f.SetFeature(f.sysop.ID, a.ID, FeatureUpload, true)
	}
	p, err := f.CreateProject(bo.ID, "hej", "")
	if err != nil {
		t.Fatal(err)
	}
	f.AddProjectMember(bo.ID, p.ID, "Cia", ProjectWrite)
	f.AddProjectMember(bo.ID, p.ID, "Dan", ProjectRead)

	area, err := f.ProjectFileArea(cia.ID, p.ID)
	if err != nil || area.Name != "hej" || area.Path() != "/projekt/hej" || !area.CanUpload || area.CanManage {
		t.Fatalf("Cias bild av arean: %+v, %v", area, err)
	}
	if a, _ := f.FileArea(bo.ID, area.ID); !a.CanManage || !a.CanUpload {
		t.Fatalf("ägarens bild: %+v", a)
	}
	if a, _ := f.FileArea(dan.ID, area.ID); a.CanUpload {
		t.Fatalf("läsrätt får ladda upp: %+v", a)
	}
	// Den som inte är med ser ingen area, och sysop ser den inte heller.
	for _, outsider := range []Account{eva, f.sysop} {
		if _, err := f.FileArea(outsider.ID, area.ID); err != ErrNotFound {
			t.Fatalf("%s ser projektets area: %v", outsider.Name, err)
		}
		if areas, _ := f.FileAreas(outsider.ID); len(areas) != 0 {
			t.Fatalf("%s listar projektets area: %+v", outsider.Name, areas)
		}
		if _, err := f.AddFile(outsider.ID, area.ID, "x", "blob-x", 1, "sum"); err != ErrNotFound {
			t.Fatalf("%s laddade upp: %v", outsider.Name, err)
		}
	}
	if _, err := f.AddFile(dan.ID, area.ID, "x", "blob-x", 1, "sum"); err != ErrReadOnly {
		t.Fatalf("läsrätt laddade upp: %v", err)
	}

	file, err := f.AddFile(cia.ID, area.ID, "bygge.tar", "blob-c", 100, "sum")
	if err != nil || !file.Approved || file.Path() != "/projekt/hej/bygge.tar" {
		t.Fatalf("filen: %+v, %v", file, err)
	}
	// Raden hamnar i projektets kanal, bara för medlemmarna.
	if len(f.rec.posted) != 1 || f.rec.posted[0].ChannelID != p.ChannelID || len(f.rec.audiences[0]) != 3 ||
		f.rec.posted[0].Body != "⬆ laddade upp bygge.tar (100 B) i filarkivet, projekt/hej" {
		t.Fatalf("raden: %+v till %v", f.rec.posted, f.rec.audiences)
	}
	if _, err := f.FetchFile(eva.ID, file.ID); err != ErrNotFound {
		t.Fatalf("utomstående hämtade: %v", err)
	}
	if _, err := f.FetchFile(f.sysop.ID, file.ID); err != ErrNotFound {
		t.Fatalf("sysop hämtade ur ett projekt: %v", err)
	}
	if got, _ := f.SearchFiles(eva.ID, "bygge", 10); len(got) != 0 {
		t.Fatalf("utomstående hittade filen: %+v", got)
	}
	if got, _ := f.NewFiles(dan.ID, 10); len(got) != 1 {
		t.Fatalf("nytt för en medlem: %+v", got)
	}
	// Ta bort: uppladdaren och ägaren, inte andra medlemmar.
	if err := f.DeleteFile(dan.ID, file.ID); err != ErrNotOwner {
		t.Fatalf("läsrätt tog bort: %v", err)
	}

	// Den som lämnar projektet ser inte längre arean.
	f.RemoveProjectMember(bo.ID, p.ID, dan.ID)
	if _, err := f.File(dan.ID, file.ID); err != ErrNotFound {
		t.Fatalf("före detta medlem ser filen: %v", err)
	}

	// Tas projektet bort försvinner filerna och deras innehåll.
	if err := f.DeleteProject(bo.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if len(blobs.deleted) != 1 || blobs.deleted[0] != "blob-c" {
		t.Fatalf("innehåll som togs bort: %v", blobs.deleted)
	}
	if _, err := f.File(cia.ID, file.ID); err != ErrNotFound {
		t.Fatalf("filen finns kvar: %v", err)
	}
}

func TestFormatSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1,0 kB", 1536: "1,5 kB", 20 << 10: "20 kB", 3 << 20: "3,0 MB", 5 << 30: "5,0 GB"} {
		if got := FormatSize(n); got != want {
			t.Errorf("FormatSize(%d) = %q, vill ha %q", n, got, want)
		}
	}
}
