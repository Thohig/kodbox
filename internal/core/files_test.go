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
	if _, err := f.UploadRoom(bo.ID, area.ID, "a.zip", false); err != ErrFeatureOff {
		t.Fatalf("utan funktionen: %v", err)
	}
	if _, err := f.AddFile(bo.ID, area.ID, "a.zip", "blob-a", 10, "sum", false); err != ErrFeatureOff {
		t.Fatalf("utan funktionen, AddFile: %v", err)
	}
	f.SetFeature(f.sysop.ID, bo.ID, FeatureUpload, true)

	// Filnamn som kunde peka fel eller gömma filen godkänns inte.
	for _, bad := range []string{"", ".dold", "a/b", `a\b`, "..", "x\x1b[2J", strings.Repeat("x", 81)} {
		if _, err := f.UploadRoom(bo.ID, area.ID, bad, false); err != ErrBadFileName {
			t.Fatalf("filnamnet %q: %v", bad, err)
		}
	}
	// å skrivet som a plus ring, som en Mac skickar det, är samma namn.
	if _, err := f.UploadRoom(bo.ID, area.ID, "ra\u030aka.txt", false); err != nil {
		t.Fatalf("filnamn i NFD: %v", err)
	}
	if room, err := f.UploadRoom(bo.ID, area.ID, "a.zip", false); err != nil || room != 1000 {
		t.Fatalf("utrymme = %d, %v", room, err)
	}
	if _, err := f.AddFile(bo.ID, area.ID, "tom.txt", "blob-0", 0, "sum", false); err != ErrEmptyFile {
		t.Fatalf("tom fil: %v", err)
	}
	if _, err := f.AddFile(bo.ID, area.ID, "stor.zip", "blob-x", 1001, "sum", false); err != ErrFileTooBig {
		t.Fatalf("för stor fil: %v", err)
	}
	file, err := f.AddFile(bo.ID, area.ID, "Hej.zip", "blob-a", 900, "abc123", false)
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
	if _, err := f.UploadRoom(bo.ID, area.ID, "hej.ZIP", false); err != ErrFileExists {
		t.Fatalf("samma namn: %v", err)
	}

	// Kontots utrymme: 1500, varav 900 är använt.
	if room, _ := f.UploadRoom(bo.ID, area.ID, "b.zip", false); room != 600 {
		t.Fatalf("utrymme kvar = %d", room)
	}
	if _, err := f.AddFile(bo.ID, area.ID, "b.zip", "blob-b", 700, "sum", false); err != ErrFileQuota {
		t.Fatalf("över kontots utrymme: %v", err)
	}
	if _, err := f.AddFile(bo.ID, area.ID, "b.zip", "blob-b", 600, "sum", false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.UploadRoom(bo.ID, area.ID, "c.zip", false); err != ErrFileQuota {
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

	file, err := f.AddFile(bo.ID, area.ID, "a.txt", "blob-a", 10, "sum", false)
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
	if _, err := f.UploadRoom(f.sysop.ID, area.ID, "a.txt", false); err != ErrFileExists {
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
	if own, err := f.AddFile(f.sysop.ID, area.ID, "b.txt", "blob-b", 10, "sum", false); err != nil || !own.Approved {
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
		if _, err := f.AddFile(outsider.ID, area.ID, "x", "blob-x", 1, "sum", false); err != ErrNotFound {
			t.Fatalf("%s laddade upp: %v", outsider.Name, err)
		}
	}
	if _, err := f.AddFile(dan.ID, area.ID, "x", "blob-x", 1, "sum", false); err != ErrReadOnly {
		t.Fatalf("läsrätt laddade upp: %v", err)
	}

	file, err := f.AddFile(cia.ID, area.ID, "bygge.tar", "blob-c", 100, "sum", false)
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

// Att spara över och byta namn, som när arkivet är monterat som en disk.
func TestReplaceAndRenameFiles(t *testing.T) {
	f, blobs := filesFixture(t)
	bo, _ := f.member("Bo")
	cia, _ := f.member("Cia")
	for _, id := range []int64{bo.ID, cia.ID} {
		f.SetFeature(f.sysop.ID, id, FeatureUpload, true)
	}
	area, err := f.CreateFileArea(f.sysop.ID, "verktyg", "")
	if err != nil {
		t.Fatal(err)
	}
	add := func(who int64, name, blob string, size int64, replace bool) (File, error) {
		return f.AddFile(who, area.ID, name, blob, size, "sum-"+blob, replace)
	}
	first, err := add(bo.ID, "Rapport.txt", "b1", 900, false)
	if err != nil {
		t.Fatal(err)
	}
	f.SetFileDescription(bo.ID, first.ID, "Vår rapport")
	f.FetchFile(cia.ID, first.ID)

	// Utrymmet är 1500. Den gamla filens 900 räknas som ledigt när den ersätts.
	if room, err := f.UploadRoom(bo.ID, area.ID, "rapport.txt", true); err != nil || room != 1000 {
		t.Fatalf("utrymme = %d, %v", room, err)
	}
	second, err := add(bo.ID, "rapport.txt", "b2", 1000, true)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := f.File(cia.ID, first.ID)
	if second.ID != first.ID || got.Blob != "b2" || got.Size != 1000 || got.SHA256 != "sum-b2" || got.Name != "rapport.txt" || got.Description != "Vår rapport" || got.Downloads != 1 {
		t.Fatalf("efter överskrivning: %+v", got)
	}
	if strings.Join(blobs.deleted, " ") != "b1" || len(f.rec.posted) != 1 {
		t.Fatalf("borttaget %v, %d rader i kanalen", blobs.deleted, len(f.rec.posted))
	}
	// Går det inte ligger den gamla kvar orörd.
	if _, err := add(bo.ID, "rapport.txt", "b3", 1001, true); err != ErrFileTooBig {
		t.Fatalf("för stor: %v", err)
	}

	// Någon annan kommer inte åt filen, varken genom att spara eller byta namn.
	if _, err := add(cia.ID, "rapport.txt", "c1", 10, true); err != ErrFileExists {
		t.Fatalf("Cia skrev över: %v", err)
	}
	mine, err := add(cia.ID, "cia.txt", "c1", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.RenameFile(cia.ID, mine.ID, "rapport.txt", true); err != ErrFileExists {
		t.Fatalf("Cia bytte namn över: %v", err)
	}
	if _, err := f.RenameFile(cia.ID, first.ID, "kapad.txt", false); err != ErrForbidden {
		t.Fatalf("Cia bytte namn på Bos fil: %v", err)
	}
	if got, _ := f.File(bo.ID, first.ID); got.Blob != "b2" || got.Name != "rapport.txt" || len(blobs.deleted) != 1 {
		t.Fatalf("Bos fil är ändrad: %+v, %v", got, blobs.deleted)
	}

	// Vanligt namnbyte, och bara stora bokstäver.
	if got, err := f.RenameFile(cia.ID, mine.ID, "Nytt.txt", false); err != nil || got.Name != "Nytt.txt" || got.ID != mine.ID {
		t.Fatalf("namnbyte: %+v, %v", got, err)
	}
	for _, name := range []string{"NYTT.txt", "NYTT.txt"} {
		if got, err := f.RenameFile(cia.ID, mine.ID, name, false); err != nil || got.Name != name {
			t.Fatalf("%s: %+v, %v", name, got, err)
		}
	}
	for _, bad := range []string{"", ".dold", "../x"} {
		if _, err := f.RenameFile(cia.ID, mine.ID, bad, false); err != ErrBadFileName {
			t.Fatalf("namnet %q: %v", bad, err)
		}
	}

	// Ett tillfälligt namn berättas inte förrän filen har fått sitt riktiga.
	posted := len(f.rec.posted)
	tmp, err := add(cia.ID, "bild.png.1f13.partial", "c2", 20, false)
	if err != nil || len(f.rec.posted) != posted {
		t.Fatalf("tillfälligt namn: %v, %d rader", err, len(f.rec.posted)-posted)
	}
	if _, err := f.RenameFile(cia.ID, tmp.ID, "bild.png", false); err != nil {
		t.Fatal(err)
	}
	if len(f.rec.posted) != posted+1 || !strings.Contains(f.rec.posted[posted].Body, "laddade upp bild.png (20 B)") {
		t.Fatalf("raderna: %+v", f.rec.posted[posted:])
	}
	// En ny version samma väg tar över den gamla raden, utan rad i kanalen.
	next, _ := add(cia.ID, "bild.png.77aa.partial", "c3", 30, false)
	if _, err := f.RenameFile(cia.ID, next.ID, "bild.png", false); err != ErrFileExists {
		t.Fatalf("utan replace: %v", err)
	}
	if got, err := f.RenameFile(cia.ID, next.ID, "bild.png", true); err != nil || got.ID != tmp.ID || got.Blob != "c3" || got.Size != 30 {
		t.Fatalf("ny version: %+v, %v", got, err)
	}
	if _, err := f.File(cia.ID, next.ID); err != ErrNotFound {
		t.Fatalf("den tillfälliga ligger kvar: %v", err)
	}
	if strings.Join(blobs.deleted, " ") != "b1 c2" || len(f.rec.posted) != posted+1 {
		t.Fatalf("borttaget %v, %d rader", blobs.deleted, len(f.rec.posted)-posted)
	}

	// Sysop får ändra andras. Då står sysop som uppladdare.
	f.SetFeature(f.sysop.ID, f.sysop.ID, FeatureUpload, true)
	if got, err := add(f.sysop.ID, "bild.png", "s1", 5, true); err != nil || got.ID != tmp.ID || got.Uploader != f.sysop.Name {
		t.Fatalf("sysop: %+v, %v", got, err)
	}

	// Den som inte längre får ladda upp får inte heller spara över eller byta namn.
	f.SetFeature(f.sysop.ID, bo.ID, FeatureUpload, false)
	if _, err := add(bo.ID, "rapport.txt", "b4", 1, true); err != ErrFeatureOff {
		t.Fatalf("utan funktionen: %v", err)
	}
	if _, err := f.RenameFile(bo.ID, first.ID, "x.txt", false); err != ErrFeatureOff {
		t.Fatalf("namnbyte utan funktionen: %v", err)
	}
}

// Det sysop har godkänt går inte att byta ut mot något annat i smyg.
func TestReplacedFileWaitsAgain(t *testing.T) {
	f, _ := filesFixture(t)
	f.Core.opts.Files.Approve = true
	bo, _ := f.member("Bo")
	cia, _ := f.member("Cia")
	f.SetFeature(f.sysop.ID, bo.ID, FeatureUpload, true)
	f.SetFeature(f.sysop.ID, cia.ID, FeatureUpload, true)
	area, _ := f.CreateFileArea(f.sysop.ID, "verktyg", "")
	file, err := f.AddFile(bo.ID, area.ID, "a.txt", "b1", 10, "s", false)
	if err != nil {
		t.Fatal(err)
	}
	// Cia ser inte filen som väntar, men namnet är taget.
	if _, err := f.AddFile(cia.ID, area.ID, "a.txt", "c1", 10, "s", true); err != ErrFileExists {
		t.Fatalf("över en väntande fil: %v", err)
	}
	waits := func(what string) {
		t.Helper()
		if _, err := f.File(cia.ID, file.ID); err != ErrNotFound {
			t.Fatalf("%s: Cia ser filen utan att den är godkänd (%v)", what, err)
		}
		if err := f.ApproveFile(f.sysop.ID, file.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.File(cia.ID, file.ID); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	waits("ny")
	if _, err := f.AddFile(bo.ID, area.ID, "a.txt", "b2", 10, "s", true); err != nil {
		t.Fatal(err)
	}
	waits("överskriven")
	if _, err := f.RenameFile(bo.ID, file.ID, "b.txt", false); err != nil {
		t.Fatal(err)
	}
	waits("nytt namn")
	other, _ := f.AddFile(bo.ID, area.ID, "c.partial", "b3", 10, "s", false)
	if _, err := f.RenameFile(bo.ID, other.ID, "b.txt", true); err != nil {
		t.Fatal(err)
	}
	waits("ersatt genom namnbyte")
}
