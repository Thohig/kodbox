package sshd

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/cvt"
	gossh "golang.org/x/crypto/ssh"

	"kodbox/internal/box"
	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/door"
	"kodbox/internal/edit"
	"kodbox/internal/files"
	"kodbox/internal/github"
	"kodbox/internal/hub"
	"kodbox/internal/limits"
	"kodbox/internal/line"
	"kodbox/internal/mail"
	"kodbox/internal/ormtornet"
	"kodbox/internal/party"
	"kodbox/internal/relay"
	"kodbox/internal/repo"
	"kodbox/internal/store"
	"kodbox/internal/vault"
	"kodbox/internal/weather"
)

// bbs är en riktig server på en ledig port, som testerna ringer upp med
// en riktig SSH-klient.
//
// Med KODBOX_TEST_SPLIT=1 i miljön körs servern delad, med växel och
// program bakom, så att alla tester kan köras på båda sätten:
//
//	KODBOX_TEST_SPLIT=1 go test ./internal/sshd
type bbs struct {
	t       *testing.T
	addr    string
	dataDir string
	core    *core.Core
	hub     *hub.Hub
	repos   *repo.Store
	doors   *door.Registry // tom om inte testet lägger dit något
	mail    *mail.Client   // satt av tester som har en e-postserver
	boxes   *box.Runner    // satt av tester som kör containrar
	sysop   core.Account

	// Bara i delad drift: stoppa, krascha och starta programmet bakom
	// växeln. Efter start pekar core och hub på det nya programmet.
	stopBackend  func()
	crashBackend func()
	startBackend func()
}

func startBBS(t *testing.T, tweak func(*config.Limits)) *bbs {
	t.Helper()
	return startBBSWith(t, os.Getenv("KODBOX_TEST_SPLIT") != "", func(cfg *config.Config) {
		if tweak != nil {
			tweak(&cfg.Limits)
		}
	})
}

// startSplitBBS startar alltid servern delad.
func startSplitBBS(t *testing.T, tweak func(*config.Config)) *bbs {
	t.Helper()
	return startBBSWith(t, true, tweak)
}

func startBBSWith(t *testing.T, split bool, tweak func(*config.Config)) *bbs {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Limits.ConnectionsPerIPPerMinute = 1000
	cfg.Limits.GuestsPerIP = 100
	cfg.Limits.GuestsTotal = 100
	cfg.Limits.CodeAttemptsPerIPPerHour = 1000
	if tweak != nil {
		tweak(&cfg)
	}
	db, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	b := &bbs{t: t, doors: door.NewRegistry(), dataDir: cfg.DataDir}
	if cfg.Mail.Enabled {
		b.mail = &mail.Client{} // testet fyller i var e-postservern finns
	}

	// newApp motsvarar att programmet startar: ny hubb, nya gränser,
	// samma databas.
	newApp := func() *line.Server {
		repos, err := repo.New(cfg.ProjectsDir())
		if err != nil {
			t.Fatal(err)
		}
		b.repos = repos
		secrets, err := vault.Open(cfg.SecretKeyPath())
		if err != nil {
			t.Fatal(err)
		}
		docs := edit.NewRooms(cfg.DraftsDir())
		t.Cleanup(docs.Close)
		var archive *files.Store
		var blobs core.Blobs
		fl := cfg.Files.WithDefaults()
		if fl.Enabled {
			if archive, err = files.New(cfg.FilesDir()); err != nil {
				t.Fatal(err)
			}
			blobs = archive
		}
		b.hub = hub.New(cfg.Limits.MaxSessions, cfg.Limits.SessionsPerAccount)
		b.hub.WatchIdle(cfg.Limits.AwayAfter())
		b.core = core.New(db, core.Options{
			Notifier:           b.hub,
			ChatRate:           limits.NewRate(cfg.Limits.ChatMessages, cfg.Limits.ChatWindow()),
			ChatMaxLength:      cfg.Limits.ChatMaxLength,
			Repos:              line.ProjectFiles{Store: repos, Docs: docs},
			ProjectsPerAccount: cfg.Limits.ProjectsPerAccount,
			MembersPerProject:  cfg.Limits.ProjectMembers,
			Vault:              secrets,
			GitHub:             cfg.GitHub.Enabled,
			Mail:               cfg.Mail.Enabled,
			Containers:         cfg.Containers.Enabled,
			Tower:              cfg.Ormtornet.Enabled(),
			Files: core.FileLimits{Enabled: fl.Enabled, MaxFile: int64(fl.MaxFileMB) << 20,
				PerAccount: int64(fl.PerAccountMB) << 20, Total: int64(fl.TotalMB) << 20, Approve: fl.Approve},
			Blobs: blobs,
		})
		srv := line.New(cfg, b.core, b.hub, repos, docs, log)
		srv.Files = archive
		srv.Doors = b.doors
		srv.Mail = b.mail
		if c := cfg.Containers.WithDefaults(); c.Enabled {
			b.boxes = box.New(box.Config{Command: c.Command, Image: c.Image, MemoryMB: c.MemoryMB, DiskMB: c.DiskMB, CPUs: c.CPUs,
				PIDs: c.PIDs, Lifetime: time.Duration(c.Hours) * time.Hour, PerAccount: c.PerAccount, Total: c.Total})
			srv.Boxes = b.boxes
		}
		if cfg.GitHub.Enabled {
			srv.GitHub = github.New(cfg.GitHub.APIURL(), cfg.GitHub.WebURL())
			srv.WatchGitHub(200 * time.Millisecond)
			stopping := srv
			t.Cleanup(func() { // innan databasen stängs
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				stopping.Shutdown(ctx)
			})
		}
		if o := cfg.Ormtornet; o.Enabled() {
			if srv.Tower, err = ormtornet.New(o.Server, o.OriginURL()); err != nil {
				t.Fatal(err)
			}
			srv.Tower.RetryWait = 50 * time.Millisecond
			srv.PartyPace = party.Pace{Window: 400 * time.Millisecond, Grace: 50 * time.Millisecond}
		}
		if w := cfg.Weather; w.Enabled {
			srv.Weather = weather.New(w.API, w.Place, w.Latitude, w.Longitude, log)
		}
		return srv
	}

	var handle Handler
	var git GitHandler
	var sftpHandler FileHandler
	if split {
		// Unix-socketar har kort maxlängd på sökvägen, så den får en
		// egen kort mapp i stället för testets långa.
		dir, err := os.MkdirTemp("/tmp", "kb")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		cfg.Socket = filepath.Join(dir, "k.sock")

		var backend *relay.Backend
		b.startBackend = func() {
			t.Helper()
			var err error
			if backend, err = relay.ListenBackend(cfg.SocketPath(), newApp(), log); err != nil {
				t.Fatal(err)
			}
			go backend.Serve()
		}
		b.stopBackend = func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			backend.Shutdown(ctx)
		}
		b.crashBackend = func() { backend.Close() }
		b.startBackend()
		t.Cleanup(func() { backend.Close() })
		gw := relay.NewGateway(cfg.SocketPath(), cfg.RestartWait(), log)
		handle, git, sftpHandler = gw.Serve, gw.Git, gw.SFTP
	} else {
		lines := newApp()
		handle = func(t line.Terminal) { lines.Serve(t) }
		git, sftpHandler = lines.Git, lines.SFTP
	}

	if !cfg.Files.Enabled {
		sftpHandler = nil
	}
	srv, err := New(cfg, log, handle, git, sftpHandler)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })

	b.addr = l.Addr().String()
	b.sysop, err = b.core.CreateSysop("Sysop", newSigner(t).PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newSigner(t *testing.T) gossh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

// member skapar ett medlemskonto och ger tillbaka dess nyckel.
func (b *bbs) member(name string) (core.Account, gossh.Signer) {
	b.t.Helper()
	code, err := b.core.CreateInvite(b.sysop.ID)
	if err != nil {
		b.t.Fatal(err)
	}
	signer := newSigner(b.t)
	account, err := b.core.Register(code, name, signer.PublicKey())
	if err != nil {
		b.t.Fatal(err)
	}
	return account, signer
}

func (b *bbs) connect(user string, auth ...gossh.AuthMethod) (*gossh.Client, error) {
	return gossh.Dial("tcp", b.addr, &gossh.ClientConfig{
		User:            user,
		Auth:            auth,
		HostKeyCallback: gossh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
}

func (b *bbs) client(user string, signer gossh.Signer) *gossh.Client {
	b.t.Helper()
	client, err := b.connect(user, gossh.PublicKeys(signer))
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { client.Close() })
	return client
}

// term är en uppringd terminal med en riktig terminalemulator i andra
// änden, så att testerna ser precis det en användare skulle se.
type term struct {
	t       *testing.T
	conn    *gossh.Client
	session *gossh.Session
	stdin   io.Writer
	mu      sync.Mutex // skyddar emu
	emu     *cvt.Emulator
	closed  chan struct{}
	bells   atomic.Int32 // så många gånger terminalen har plingat
}

// Write tar emot det servern ritar.
func (tm *term) Write(p []byte) (int, error) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.emu.Write(p)
}

// dial ringer upp med en terminal i given storlek.
func (b *bbs) dial(user string, signer gossh.Signer, cols, rows int) *term {
	b.t.Helper()
	conn := b.client(user, signer)
	session, err := conn.NewSession()
	if err != nil {
		b.t.Fatal(err)
	}
	tm := &term{t: b.t, conn: conn, session: session, emu: cvt.NewEmulator(cols, rows), closed: make(chan struct{})}
	tm.emu.SetCallbacks(cvt.Callbacks{Bell: func() { tm.bells.Add(1) }})
	tm.stdin, _ = session.StdinPipe()
	stdout, _ := session.StdoutPipe()
	if err := session.RequestPty("xterm-256color", rows, cols, gossh.TerminalModes{}); err != nil {
		b.t.Fatal(err)
	}
	if err := session.Shell(); err != nil {
		b.t.Fatal(err)
	}
	go func() {
		io.Copy(tm, stdout)
		close(tm.closed)
	}()
	go io.Copy(tm.stdin, tm.emu) // terminalens svar på programmets frågor
	b.t.Cleanup(func() { tm.emu.Close() })
	return tm
}

// text är det som står på skärmen just nu.
func (tm *term) text() string {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.emu.String()
}

func (tm *term) altScreen() bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.emu.IsAltScreen()
}

// expect väntar tills texten står på skärmen.
func (tm *term) expect(want string) {
	tm.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(tm.text(), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	tm.t.Fatalf("väntade förgäves på %q. Skärmen:\n%s", want, tm.text())
}

// typeLine skriver en rad och trycker Enter.
func (tm *term) typeLine(s string) { io.WriteString(tm.stdin, s+"\r") }

func (tm *term) press(keys string) { io.WriteString(tm.stdin, keys) }

// expectHangUp väntar på att servern lägger på.
func (tm *term) expectHangUp() {
	tm.t.Helper()
	select {
	case <-tm.closed:
	case <-time.After(8 * time.Second):
		tm.t.Fatalf("servern lade inte på. Skärmen:\n%s", tm.text())
	}
}

// --- Inget annat än terminalprogrammet ---

func TestOnlyKeyLogin(t *testing.T) {
	b := startBBS(t, nil)
	if _, err := b.connect("sysop", gossh.Password("hemligt")); err == nil {
		t.Fatal("lösenord godkändes")
	}
	answer := func(string, string, []string, []bool) ([]string, error) { return nil, nil }
	if _, err := b.connect("sysop", gossh.KeyboardInteractive(answer)); err == nil {
		t.Fatal("keyboard-interactive godkändes")
	}
	if _, err := b.connect("sysop"); err == nil {
		t.Fatal("inloggning utan nyckel godkändes")
	}
}

func TestNoShellExecSftpOrForwarding(t *testing.T) {
	b := startBBS(t, nil)
	_, signer := b.member("Åsa")
	client := b.client("åsa", signer)

	session, _ := client.NewSession()
	if out, err := session.CombinedOutput("id"); err == nil {
		t.Fatalf("exec gick igenom: %q", out)
	}

	session, _ = client.NewSession()
	if err := session.RequestSubsystem("sftp"); err == nil {
		t.Fatal("SFTP gick igenom")
	}

	// Utan terminal: ingen session, bara en förklaring.
	session, _ = client.NewSession()
	out, _ := session.StdoutPipe()
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	text, _ := io.ReadAll(out)
	if err := session.Wait(); err == nil || !strings.Contains(string(text), "terminal") {
		t.Fatalf("utan terminal: %q, %v", text, err)
	}

	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if conn, err := client.Dial("tcp", target.Addr().String()); err == nil {
		conn.Close()
		t.Fatal("port forwarding (-L) gick igenom")
	}
	if l, err := client.Listen("tcp", "127.0.0.1:0"); err == nil {
		l.Close()
		t.Fatal("omvänd port forwarding (-R) gick igenom")
	}
	if l, err := client.ListenUnix("/tmp/kodbox-test.sock"); err == nil {
		l.Close()
		t.Fatal("forwarding av unix-socket gick igenom")
	}
}

// --- Inringning ---

func TestUnknownKeyOnlyGetsTheCodeScreen(t *testing.T) {
	b := startBBS(t, nil)
	// Användarnamnet "Sysop" ger ingenting: kontot avgörs av nyckeln.
	tm := b.dial("Sysop", newSigner(t), 80, 24)
	tm.expect("Kod:")

	// Menyns tangenter gör ingenting här, de hamnar bara i kodfältet.
	tm.press("csl")
	time.Sleep(100 * time.Millisecond)
	if strings.Contains(tm.text(), "Huvudmeny") {
		t.Fatal("gästen kom förbi kodskärmen")
	}
	if online := b.hub.Online(); len(online) != 0 {
		t.Fatalf("gästen syns som inloggad: %+v", online)
	}
}

func TestRegisterWithInviteCode(t *testing.T) {
	b := startBBS(t, nil)
	code, _ := b.core.CreateInvite(b.sysop.ID)
	signer := newSigner(t)

	tm := b.dial("vemsomhelst", signer, 80, 24)
	tm.expect("Kod:")
	tm.typeLine("FELFE-LFELF-ELFEL-FELFE")
	tm.expect("ogiltig")
	tm.typeLine(strings.ToLower(code))
	tm.expect("Namn:")
	tm.typeLine("Sysop") // upptaget
	tm.expect("upptaget")
	tm.typeLine("Åsa-Örjan")
	tm.expect("Huvudmeny")
	tm.expect("Åsa-Örjan")

	if online := b.hub.Online(); len(online) != 1 || online[0].Name != "Åsa-Örjan" {
		t.Fatalf("Online = %+v", online)
	}
	tm.press("l")
	tm.expect("CARRIER")
	tm.expectHangUp()
	if online := b.hub.Online(); len(online) != 0 {
		t.Fatalf("kvar efter Lägg på: %+v", online)
	}

	// Nästa gång känns nyckeln igen, oavsett användarnamn.
	tm = b.dial("root", signer, 80, 24)
	tm.expect("Huvudmeny")
	tm.expect("Åsa-Örjan")
}

func TestAddSecondKeyWithKeyCode(t *testing.T) {
	b := startBBS(t, nil)
	åsa, _ := b.member("Åsa")
	code, _ := b.core.CreateKeyCode(åsa.ID)

	laptop := newSigner(t)
	tm := b.dial("x", laptop, 80, 24)
	tm.expect("Kod:")
	tm.typeLine(code)
	tm.expect("Huvudmeny")
	if got, err := b.core.Login(laptop.PublicKey()); err != nil || got.ID != åsa.ID {
		t.Fatalf("den nya nyckeln hör till %+v, %v", got, err)
	}
}

func TestCodeAttemptsPerConnection(t *testing.T) {
	b := startBBS(t, nil)
	tm := b.dial("x", newSigner(t), 80, 24)
	tm.expect("Kod:")
	for i := 0; i < 4; i++ {
		tm.typeLine("FELFE-LFELF-ELFEL-FELFE")
	}
	tm.expect("kodförsök")
	tm.expectHangUp()
}

func TestCodeAttemptsPerIP(t *testing.T) {
	b := startBBS(t, func(l *config.Limits) { l.CodeAttemptsPerIPPerHour = 2 })
	code, _ := b.core.CreateInvite(b.sysop.ID)
	for i := 0; i < 2; i++ {
		tm := b.dial("x", newSigner(t), 80, 24)
		tm.expect("Kod:")
		tm.typeLine("FELFE-LFELF-ELFEL-FELFE")
		tm.expect("ogiltig")
	}
	// Tredje försöket från samma adress nekas, även med rätt kod.
	tm := b.dial("x", newSigner(t), 80, 24)
	tm.expect("Kod:")
	tm.typeLine(code)
	tm.expect("kodförsök")
	tm.expectHangUp()
	if _, err := b.core.CheckCode(code); err != nil {
		t.Fatal("koden förbrukades trots spärren")
	}
}

func TestGuestLimits(t *testing.T) {
	b := startBBS(t, func(l *config.Limits) { l.GuestsPerIP = 2 })
	first := b.dial("x", newSigner(t), 80, 24)
	first.expect("Kod:")
	b.dial("x", newSigner(t), 80, 24).expect("Kod:")
	third := b.dial("x", newSigner(t), 80, 24)
	third.expect("oregistrerade")
	third.expectHangUp()

	// Medlemmar räknas inte som gäster.
	_, signer := b.member("Åsa")
	b.dial("x", signer, 80, 24).expect("Huvudmeny")

	// När en gäst lägger på blir platsen ledig.
	first.press("\x03")
	first.expectHangUp()
	b.dial("x", newSigner(t), 80, 24).expect("Kod:")
}

func TestGuestTimeout(t *testing.T) {
	b := startBBS(t, func(l *config.Limits) { l.GuestTimeoutSeconds = 1 })
	tm := b.dial("x", newSigner(t), 80, 24)
	tm.expect("Kod:")
	tm.expect("gick")
	tm.expectHangUp()

	// En medlem har ingen sådan tidsgräns.
	_, signer := b.member("Åsa")
	member := b.dial("x", signer, 80, 24)
	member.expect("Huvudmeny")
	time.Sleep(1500 * time.Millisecond)
	select {
	case <-member.closed:
		t.Fatal("medlemmen kopplades ner av gästgränsen")
	default:
	}
}

func TestConnectionRatePerIP(t *testing.T) {
	b := startBBS(t, func(l *config.Limits) { l.ConnectionsPerIPPerMinute = 3 })
	signer := newSigner(t)
	for i := 0; i < 3; i++ {
		b.client("x", signer)
	}
	if client, err := b.connect("x", gossh.PublicKeys(signer)); err == nil {
		client.Close()
		t.Fatal("fjärde anslutningen inom en minut släpptes igenom")
	}
}

// --- Sessioner ---

func TestSessionsPerAccount(t *testing.T) {
	b := startBBS(t, func(l *config.Limits) { l.SessionsPerAccount = 2 })
	_, signer := b.member("Åsa")
	b.dial("x", signer, 80, 24).expect("Huvudmeny")
	b.dial("x", signer, 80, 24).expect("Huvudmeny")
	third := b.dial("x", signer, 80, 24)
	third.expect("enheter")
	third.expectHangUp()
	if online := b.hub.Online(); len(online) != 1 || online[0].Sessions != 2 {
		t.Fatalf("Online = %+v", online)
	}
}

func TestDisableBreaksLiveSessions(t *testing.T) {
	b := startBBS(t, nil)
	åsa, åsaKey := b.member("Åsa")
	_, boKey := b.member("Bo")

	phone := b.dial("x", åsaKey, 40, 20)
	laptop := b.dial("x", åsaKey, 80, 24)
	bo := b.dial("x", boKey, 80, 24)
	phone.expect("Huvudmeny")
	laptop.expect("Huvudmeny")
	bo.expect("Huvudmeny")

	if err := b.core.DisableAccount(b.sysop.ID, åsa.ID, "test"); err != nil {
		t.Fatal(err)
	}
	for _, tm := range []*term{phone, laptop} {
		tm.expect("avstängt")
		tm.expectHangUp()
	}
	select {
	case <-bo.closed:
		t.Fatal("fel konto kopplades ner")
	default:
	}
	// Och kontot kommer inte in igen.
	again := b.dial("x", åsaKey, 80, 24)
	again.expect("avstängt")
	again.expectHangUp()
	if strings.Contains(again.text(), "Huvudmeny") {
		t.Fatal("avstängt konto kom in")
	}
}

func TestCtrlCHangsUp(t *testing.T) {
	b := startBBS(t, nil)
	_, signer := b.member("Åsa")
	tm := b.dial("x", signer, 80, 24)
	tm.expect("Huvudmeny")
	tm.press("\x03")
	tm.expect("CARRIER")
	tm.expectHangUp()
}

// --- Välkomstskärm och närvaro ---

func TestWelcomeShowsSinceLast(t *testing.T) {
	b := startBBS(t, nil)
	åsa, åsaKey := b.member("Åsa")
	bo, _ := b.member("Bo")
	chans, _ := b.core.Channels(åsa.ID)
	general := chans[0].ID

	tm := b.dial("x", åsaKey, 80, 24)
	tm.expect("nget nytt")
	tm.press("l")
	tm.expectHangUp()

	b.core.Post(bo.ID, general, "Hallå där")
	last, _ := b.core.Post(bo.ID, general, "Någon hemma?")

	tm = b.dial("x", åsaKey, 80, 24)
	tm.expect("#allmänt")
	tm.expect("2 olästa")
	tm.expect("Någon hemma?")

	// Det som kommer medan man står i menyn dyker upp direkt.
	last, _ = b.core.Post(bo.ID, general, "Tredje raden")
	tm.expect("Tredje raden")

	// När kanalen är läst är det inget nytt nästa gång.
	b.core.MarkRead(åsa.ID, general, last.ID)
	tm = b.dial("x", åsaKey, 80, 24)
	tm.expect("nget nytt")
}

func TestWhoIsOnlineLive(t *testing.T) {
	b := startBBS(t, nil)
	_, åsaKey := b.member("Åsa")
	_, boKey := b.member("Bosse")

	åsa := b.dial("x", åsaKey, 80, 24)
	åsa.expect("ensam")
	åsa.press("v")
	åsa.expect("(du)")
	if strings.Contains(åsa.text(), "Bosse") {
		t.Fatal("Bosse syns innan han har ringt upp")
	}

	bo := b.dial("x", boKey, 80, 24)
	bo.expect("Huvudmeny")
	åsa.expect("2 inne just nu")
	åsa.expect("Bosse")

	bo.press("l")
	bo.expectHangUp()
	åsa.expect("1 inne just nu")
	if strings.Contains(åsa.text(), "Bosse") {
		t.Fatal("Bosse står kvar efter att ha lagt på")
	}
}

// show skriver ut skärmen i testloggen (go test -v -run Tour).
func (tm *term) show(label string) {
	tm.t.Helper()
	tm.t.Logf("%s\n┌%s┐\n%s\n└%s┘", label, strings.Repeat("─", tm.emu.Width()), tm.text(), strings.Repeat("─", tm.emu.Width()))
}

func TestClientWithoutWindowSizeGetsEightyByTwentyFour(t *testing.T) {
	b := startBBS(t, nil)
	session, err := b.client("x", newSigner(t)).NewSession()
	if err != nil {
		t.Fatal(err)
	}
	tm := &term{t: t, session: session, emu: cvt.NewEmulator(80, 24), closed: make(chan struct{})}
	stdout, _ := session.StdoutPipe()
	if err := session.RequestPty("xterm", 0, 0, gossh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	go io.Copy(tm, stdout)
	go io.Copy(io.Discard, tm.emu)
	tm.expect("Kod:")
	tm.expect("Ctrl+C lägg på")
}

func parseGitForTest(command []string) (string, string, bool) { return line.ParseGit(command) }
