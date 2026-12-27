package sshd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"

	"kodbox/internal/config"
	"kodbox/internal/core"
)

func archiveOn(cfg *config.Config) {
	cfg.Files = config.Files{Enabled: true, MaxFileMB: 1, PerAccountMB: 2, TotalMB: 8}
}

// sftpClient ansluter med en riktig sftp-klient.
func (b *bbs) sftpClient(signer gossh.Signer) *sftp.Client {
	b.t.Helper()
	client, err := sftp.NewClient(b.client("x", signer))
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { client.Close() })
	return client
}

// put skickar en fil och ger felet från att skriva eller stänga den.
func put(c *sftp.Client, path string, data []byte) error {
	f, err := c.Create(path)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func names(t *testing.T, c *sftp.Client, dir string) string {
	t.Helper()
	list, err := c.ReadDir(dir)
	if err != nil {
		t.Fatalf("ls %s: %v", dir, err)
	}
	var out []string
	for _, info := range list {
		out = append(out, info.Name())
	}
	return strings.Join(out, " ")
}

func testArchiveOverSFTP(t *testing.T, b *bbs) {
	bo, boKey := b.member("Bo")
	cia, ciaKey := b.member("Cia")
	_, danKey := b.member("Dan")
	if _, err := b.core.CreateFileArea(b.sysop.ID, "verktyg", "Små program"); err != nil {
		t.Fatal(err)
	}
	p, err := b.core.CreateProject(bo.ID, "hej", "")
	if err != nil {
		t.Fatal(err)
	}
	b.core.AddProjectMember(bo.ID, p.ID, "Cia", core.ProjectRead)
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureUpload, true)

	// En okänd nyckel kommer inte in.
	if conn, err := b.connect("x", gossh.PublicKeys(newSigner(t))); err == nil {
		if c, err := sftp.NewClient(conn); err == nil {
			if _, err := c.ReadDir("/"); err == nil {
				t.Fatal("en okänd nyckel fick läsa filarkivet")
			}
			c.Close()
		}
		conn.Close()
	}

	boC, ciaC, danC := b.sftpClient(boKey), b.sftpClient(ciaKey), b.sftpClient(danKey)

	// Trädet: areorna, och projektens för den som är med.
	if got := names(t, boC, "/"); got != "verktyg projekt" {
		t.Fatalf("Bos rot: %q", got)
	}
	if got := names(t, boC, "/projekt"); got != "hej" {
		t.Fatalf("Bos projekt: %q", got)
	}
	if got := names(t, danC, "/"); got != "verktyg" {
		t.Fatalf("Dans rot: %q", got)
	}
	if _, err := danC.ReadDir("/projekt/hej"); err == nil {
		t.Fatal("en utomstående såg projektets area")
	}
	// Inget utanför arkivet går att nå.
	for _, path := range []string{"/etc/passwd", "/verktyg/../../etc/passwd", "/../data/kodbox.db", "/verktyg/a/b"} {
		if _, err := boC.Open(path); err == nil {
			t.Fatalf("%s gick att öppna", path)
		}
	}

	// Utan funktionen går det inte att ladda upp.
	small := []byte("hej från Bo\n")
	if err := put(danC, "/verktyg/dan.txt", small); err == nil {
		t.Fatal("uppladdning utan funktionen gick igenom")
	}
	// Med den går det, och filen kommer tillbaka byte för byte.
	big := bytes.Repeat([]byte("0123456789abcdef"), 40_000) // 640 kB, flera sftp-paket
	if err := put(boC, "/verktyg/stor.bin", big); err != nil {
		t.Fatal(err)
	}
	if err := put(boC, "/verktyg/hej.txt", small); err != nil {
		t.Fatal(err)
	}
	if got := names(t, danC, "/verktyg"); got != "hej.txt stor.bin" {
		t.Fatalf("filerna i arean: %q", got)
	}
	info, err := danC.Stat("/verktyg/stor.bin")
	if err != nil || info.Size() != int64(len(big)) || info.IsDir() {
		t.Fatalf("stat: %+v, %v", info, err)
	}
	f, err := danC.Open("/verktyg/stor.bin")
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	f.Close()
	if err != nil || !bytes.Equal(got, big) {
		t.Fatalf("filen kom inte tillbaka hel: %d byte, %v", len(got), err)
	}
	area, _ := b.core.FileAreaByName(bo.ID, "verktyg", false)
	stored, err := b.core.FileByName(bo.ID, area.ID, "stor.bin")
	sum := sha256.Sum256(big)
	if err != nil || stored.SHA256 != hex.EncodeToString(sum[:]) || stored.Downloads != 1 || stored.Uploader != "Bo" {
		t.Fatalf("den sparade filen: %+v, %v", stored, err)
	}

	// Ingen annan skriver över filen, byter namn på den eller tar bort den.
	b.core.SetFeature(b.sysop.ID, cia.ID, core.FeatureUpload, true)
	if err := put(ciaC, "/verktyg/hej.txt", []byte("kapad")); err == nil {
		t.Fatal("någon annan skrev över filen")
	}
	if err := ciaC.PosixRename("/verktyg/hej.txt", "/verktyg/kapad.txt"); err == nil {
		t.Fatal("någon annan bytte namn på filen")
	}
	if err := danC.Remove("/verktyg/hej.txt"); err == nil {
		t.Fatal("någon annan tog bort filen")
	}
	read := func(c *sftp.Client, path string) string {
		t.Helper()
		f, err := c.Open(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// Bo sparar en ny version. Tills den är framme läser Dan den gamla.
	w, err := boC.Create("/verktyg/hej.txt")
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("ny version\n"))
	if got := read(danC, "/verktyg/hej.txt"); got != string(small) {
		t.Fatalf("mitt i en överskrivning: %q", got)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got := read(danC, "/verktyg/hej.txt"); got != "ny version\n" {
		t.Fatalf("efter överskrivning: %q", got)
	}
	// Att ändra en bit eller lägga till i slutet går inte, och filen är orörd.
	for _, flags := range []int{os.O_WRONLY, os.O_WRONLY | os.O_APPEND, os.O_WRONLY | os.O_CREATE | os.O_EXCL} {
		if f, err := boC.OpenFile("/verktyg/hej.txt", flags); err == nil {
			f.Close()
			t.Fatalf("filen öppnades med flaggorna %x", flags)
		}
	}
	// Skicka under ett tillfälligt namn och byt sedan, som rclone.
	if err := put(boC, "/verktyg/hej.txt.12ab.partial", small); err != nil {
		t.Fatal(err)
	}
	if err := boC.Rename("/verktyg/hej.txt.12ab.partial", "/verktyg/hej.txt"); err == nil {
		t.Fatal("ett vanligt namnbyte skrev över en fil")
	}
	if err := boC.PosixRename("/verktyg/hej.txt.12ab.partial", "/verktyg/hej.txt"); err != nil {
		t.Fatal(err)
	}
	if got := read(danC, "/verktyg/hej.txt"); got != string(small) {
		t.Fatalf("efter namnbyte: %q", got)
	}
	for _, to := range []string{"/hej.txt", "/projekt/hej/hej.txt", "/verktyg", "/verktyg/.dold", "/verktyg/../../hej.txt"} {
		if err := boC.PosixRename("/verktyg/hej.txt", to); err == nil {
			t.Fatalf("filen flyttades till %s", to)
		}
	}
	// Det gamla innehållet är borta från disk: bara de två filerna finns.
	if stored, _ := filepath.Glob(filepath.Join(b.dataDir, "files", "*")); len(stored) != 2 {
		t.Fatalf("på disk: %v", stored)
	}
	// För stor fil (gränsen är 1 MB): inget blir kvar.
	if err := put(boC, "/verktyg/enorm.bin", bytes.Repeat(big, 2)); err == nil {
		t.Fatal("en för stor fil togs emot")
	}
	// Kontots utrymme (2 MB): 640 kB är använt, en till ryms, en tredje inte.
	if err := put(boC, "/verktyg/stor2.bin", big); err != nil {
		t.Fatal(err)
	}
	if err := put(boC, "/verktyg/stor3.bin", bytes.Repeat(big, 2)[:900_000]); err == nil {
		t.Fatal("kontot gick över sitt utrymme")
	}
	// Mappar går inte att skapa, och filer läggs inte utanför en area.
	if err := boC.Mkdir("/egen"); err == nil {
		t.Fatal("en mapp skapades")
	}
	if err := put(boC, "/lös.txt", small); err == nil {
		t.Fatal("en fil hamnade utanför areorna")
	}
	if got := names(t, boC, "/verktyg"); got != "stor2.bin hej.txt stor.bin" {
		t.Fatalf("filerna efter försöken: %q", got)
	}

	// En överföring som bryts blir ingen fil.
	half, err := boC.Create("/verktyg/halv.bin")
	if err != nil {
		t.Fatal(err)
	}
	half.Write(small)
	boC.Close()
	time.Sleep(300 * time.Millisecond)
	if _, err := danC.Stat("/verktyg/halv.bin"); err == nil {
		t.Fatal("en avbruten uppladdning blev en fil")
	}
	left, _ := filepath.Glob(filepath.Join(b.dataDir, "files", "tmp-*"))
	if len(left) != 0 {
		t.Fatalf("avbrutna uppladdningar ligger kvar: %v", left)
	}
	boC = b.sftpClient(boKey)

	// Projektets area: läsrätt hämtar men skickar inte, även med funktionen.
	if err := put(boC, "/projekt/hej/bygge.tar", small); err != nil {
		t.Fatal(err)
	}
	if err := put(ciaC, "/projekt/hej/cia.txt", small); err == nil {
		t.Fatal("läsrätt laddade upp i projektet")
	}
	if f, err := ciaC.Open("/projekt/hej/bygge.tar"); err != nil {
		t.Fatal(err)
	} else {
		f.Close()
	}
	if _, err := danC.Stat("/projekt/hej/bygge.tar"); err == nil {
		t.Fatal("en utomstående såg projektets fil")
	}

	// Uppladdaren tar bort sin fil, och innehållet försvinner från disk.
	if err := boC.Remove("/verktyg/stor.bin"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(b.dataDir, "files", stored.Blob)); !os.IsNotExist(err) {
		t.Fatalf("innehållet ligger kvar på disk: %v", err)
	}

	// Ett avstängt konto kommer inte åt något, inte ens på en öppen anslutning.
	b.core.DisableAccount(b.sysop.ID, cia.ID, "")
	if _, err := ciaC.ReadDir("/"); err == nil {
		t.Fatal("ett avstängt konto läste filarkivet")
	}
}

func TestArchiveOverSFTP(t *testing.T)      { testArchiveOverSFTP(t, startBBSWith(t, false, archiveOn)) }
func TestArchiveOverSFTPSplit(t *testing.T) { testArchiveOverSFTP(t, startSplitBBS(t, archiveOn)) }

// TestArchiveWithOpenSSH provar med de riktiga klienterna sftp och scp.
func TestArchiveWithOpenSSH(t *testing.T) {
	for _, tool := range []string{"sftp", "scp"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " finns inte här")
		}
	}
	b := startBBSWith(t, false, archiveOn)
	bo := b.gitUser("Bo")
	b.core.SetFeature(b.sysop.ID, bo.account.ID, core.FeatureUpload, true)
	b.core.CreateFileArea(b.sysop.ID, "verktyg", "")
	_, port, _ := net.SplitHostPort(b.addr)
	opts := []string{"-F", "/dev/null", "-i", bo.keyFile, "-o", "IdentitiesOnly=yes", "-o", "Port=" + port,
		"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR"}
	dir := t.TempDir()
	local := filepath.Join(dir, "hej.txt")
	os.WriteFile(local, []byte("hej med scp\n"), 0o644)
	run := func(stdin string, name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, append(append([]string{}, opts...), args...)...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return string(out)
	}
	run("", "scp", local, "127.0.0.1:/verktyg/")
	run("", "scp", "127.0.0.1:/verktyg/hej.txt", filepath.Join(dir, "tillbaka.txt"))
	if got, _ := os.ReadFile(filepath.Join(dir, "tillbaka.txt")); string(got) != "hej med scp\n" {
		t.Fatalf("scp gav tillbaka %q", got)
	}
	os.WriteFile(filepath.Join(dir, "två.txt"), []byte("två\n"), 0o644)
	out := run("put två.txt /verktyg/\nls -1 /verktyg\nget /verktyg/två.txt hämtad.txt\n", "sftp", "-b", "-", "127.0.0.1")
	if !strings.Contains(out, "/verktyg/hej.txt") || !strings.Contains(out, "/verktyg/tv\\303\\245.txt") {
		t.Fatalf("sftp ls: %s", out)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "hämtad.txt")); string(got) != "två\n" {
		t.Fatalf("sftp get gav %q", got)
	}
}

// TestArchiveScreens går igenom filarkivet i gränssnittet.
func TestArchiveScreens(t *testing.T) {
	b := startBBSWith(t, os.Getenv("KODBOX_TEST_SPLIT") != "", archiveOn)
	bo, boKey := b.member("Bo")
	_, ciaKey := b.member("Cia")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureUpload, true)

	// Sysop skapar en area.
	sysopKey := newSigner(t)
	code, _ := b.core.CreateKeyCode(b.sysop.ID)
	st := b.dial("x", sysopKey, 80, 24)
	st.expect("Kod:")
	st.typeLine(code)
	st.expect("[F] Filarkiv")
	st.press("f")
	st.expect("Det finns inga areor än. Tryck N")
	st.press("n")
	st.expect("Areans namn:")
	st.typeLine("Texter")
	st.expect("Beskrivning")
	st.typeLine("Läsvärt")
	st.expect("Arean texter är skapad.")

	// Cia ser arean men får inte ladda upp.
	ct := b.dial("x", ciaKey, 80, 24)
	ct.expect("[F] Filarkiv")
	ct.press("f")
	ct.expect("texter")
	ct.expect("0 filer")
	ct.expect("Läsvärt")
	ct.expect("Att ladda upp är inte påslaget för ditt konto")
	ct.never("N ny area")

	// Anvisningen för att montera arkivet, bred och smal.
	ct.press("m")
	ct.expect("Filarkiv · Som en disk")
	ct.expect("rclone config create kodbox sftp host")
	ct.show("Filarkivet som en disk")
	ct.press("\x1b[6~")
	ct.expect("umount ~/Kodbox")
	ct.press("\x1b")
	ct.expect("0 filer")
	mt := b.dial("x", ciaKey, 38, 20)
	mt.expect("[F] Filarkiv")
	mt.press("f")
	mt.expect("texter")
	mt.press("m")
	mt.expect("brew install rclone")
	mt.show("Filarkivet som en disk, smalt")
	mt.press("\x1b")
	mt.expect("texter")

	// Bo skickar en fil med sftp. Cia ser den dyka upp som ny.
	text := "Rad ett\nRad två med \x1b[31mfärgkod\n"
	if err := put(b.sftpClient(boKey), "/texter/LASMIG.TXT", []byte(text)); err != nil {
		t.Fatal(err)
	}
	ct.expect("1 fil")
	ct.expect("1 ny")
	ct.show("Filarkiv")
	ct.press("\r")
	ct.expect("LASMIG.TXT")
	ct.expect("Bo")
	ct.expect("ny")
	ct.press("\r")
	ct.expect("Ingen beskrivning än.")
	ct.expect("sftp kodbox:/texter/LASMIG.TXT")
	ct.expect("SHA-256")
	ct.never("B beskriv")
	// Läsa en textfil: styrkoderna är borta.
	ct.press("l")
	ct.expect("Rad två med [31mfärgkod")
	ct.press("\x1b")
	ct.expect("0 hämtningar")

	// Bo beskriver sin fil.
	bt := b.dial("x", boKey, 80, 24)
	bt.expect("[F] Filarkiv")
	bt.press("f")
	bt.expect("put fil.zip /texter/")
	bt.expect("Du använder")
	bt.press("\r")
	bt.expect("LASMIG.TXT")
	bt.press("\r")
	bt.expect("Tryck B för att skriva en.")
	bt.press("b")
	bt.expect("Beskriv LASMIG.TXT")
	bt.press("Läs det här först.")
	bt.press("\x13") // Ctrl+S
	bt.expect("Beskrivningen är sparad.")
	bt.expect("Läs det här först.")
	bt.show("Filarkiv, en fil")

	// Sökning hittar den på beskrivningen.
	ct.press("\x1b")
	ct.expect("Enter visa")
	ct.press("\x1b")
	ct.expect("S nytt")
	ct.press("/")
	ct.expect("Sök:")
	ct.typeLine("först")
	ct.expect("Sökning: först")
	ct.expect("LASMIG.TXT")
	ct.press("\x1b")
	ct.expect("S nytt")

	// Raden i chatten.
	ct.press("\x1b")
	ct.expect("Lägg på")
	ct.press("c")
	ct.expect("Bo: ⬆ laddade upp LASMIG.TXT")

	// Bo tar bort filen.
	bt.press("t")
	bt.expect("Ta bort LASMIG.TXT? Det går inte att ångra.")
	bt.press("j")
	bt.expect("Filen LASMIG.TXT är borttagen.")
	bt.expect("Här finns inga filer än.")
}

// TestArchiveOffHidesEverything: utan [files] finns varken menyval
// eller sftp.
func TestArchiveOffHidesEverything(t *testing.T) {
	b := startBBS(t, nil)
	_, key := b.member("Bo")
	tm := b.dial("x", key, 80, 24)
	tm.expect("Lägg på")
	tm.never("[F] Filarkiv")
	if c, err := sftp.NewClient(b.client("x", key)); err == nil {
		c.Close()
		t.Fatal("sftp gick igenom fast filarkivet är avstängt")
	}
}

// TestArchiveFileIntoContainer: en fil i projektets area kopieras in i
// den egna containern för projektet.
func TestArchiveFileIntoContainer(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "c"), 0o755)
	script := filepath.Join(dir, "podman")
	if err := os.WriteFile(script, []byte(strings.Replace(fakePodman, "%s", dir, 1)), 0o755); err != nil {
		t.Fatal(err)
	}
	b := startBBSWith(t, false, func(cfg *config.Config) {
		archiveOn(cfg)
		cfg.Containers = config.Containers{Enabled: true, Command: script, Image: "testbild", PerAccount: 1}
	})
	bo, boKey := b.member("Bo")
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureUpload, true)
	b.core.SetFeature(b.sysop.ID, bo.ID, core.FeatureRun, true)
	p, err := b.core.CreateProject(bo.ID, "hej", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := put(b.sftpClient(boKey), "/projekt/hej/data.csv", []byte("a;b\n1;2\n")); err != nil {
		t.Fatal(err)
	}
	open := func(tm *term) {
		tm.expect("[P] Projekt")
		tm.press("p")
		tm.expect("Enter öppna")
		tm.press("\r")
		tm.expect("[A] Filarkiv")
		tm.press("a")
		tm.expect("data.csv")
		tm.press("\r")
		tm.expect("sftp kodbox:/projekt/hej/data.csv")
	}

	// Utan container finns inget val.
	tm := b.dial("x", boKey, 80, 24)
	open(tm)
	tm.never("till containern")
	tm.press("\x1b")
	tm.expect("Enter visa")
	tm.press("\x1b")
	tm.expect("[R] Kör koden i en container")

	// Med containern igång går filen att kopiera in.
	work := filepath.Join(dir, "c", "kodbox-p"+itoa(p.ID)+"-a"+itoa(bo.ID), "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	tm.press("a")
	tm.expect("data.csv")
	tm.press("\r")
	tm.expect("C till containern")
	tm.press("c")
	tm.expect("Filen ligger i /work i din container.")
	if got, err := os.ReadFile(filepath.Join(work, "data.csv")); err != nil || string(got) != "a;b\n1;2\n" {
		t.Fatalf("filen i containern: %q, %v", got, err)
	}
}

// TestChatBoxOnMenu: huvudmenyn visar de senaste raderna i en ruta i en
// bred terminal, med vilka som skriver, men aldrig andras projekt.
func TestChatBoxOnMenu(t *testing.T) {
	b, åsa, bo := twoInChat(t, 80, 24)
	cia, ciaKey := b.member("Cia")
	_ = cia
	åsaAccount, _ := b.core.AccountFromServer("Åsa")
	p, err := b.core.CreateProject(åsaAccount.ID, "hemligt", "")
	if err != nil {
		t.Fatal(err)
	}
	b.core.Post(åsaAccount.ID, p.ChannelID, "bara för medlemmar")
	åsa.typeLine("Hej från Åsa")
	bo.expect("Åsa: Hej från Åsa")

	ct := b.dial("x", ciaKey, 80, 24)
	ct.expect("Sedan sist i chatten · 1 oläst")
	ct.expect("● ")
	ct.expect("#allmänt Åsa: Hej från Åsa")
	ct.never("bara för medlemmar")

	// Nya rader och den som skriver syns direkt.
	bo.press("Jag skri")
	ct.expect("Bo skriver ...")
	bo.typeLine("ver klart")
	ct.expect("#allmänt Bo: Jag skriver klart")
	ct.expect("2 olästa")
	ct.show("Huvudmenyn med chattruta")

	// Efter ett besök i chatten är inget oläst, men raderna står kvar.
	ct.press("c")
	ct.expect("Bo: Jag skriver klart")
	ct.press("\x1b")
	ct.expect("Sedan sist i chatten · inget nytt")
	ct.expect("#allmänt Bo: Jag skriver klart")

	// Smalt: ingen ruta, utan "Sedan sist" som förut.
	b.core.Post(åsaAccount.ID, 1, "en rad till")
	nt := b.dial("x", ciaKey, 38, 20)
	nt.expect("1 ny rad")
	nt.never("╭")
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
