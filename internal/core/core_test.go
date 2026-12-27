package core

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"kodbox/internal/limits"
	"kodbox/internal/store"
	"kodbox/internal/vault"
)

// recorder samlar det som core meddelar hubben.
type recorder struct {
	posted, deleted []Message
	audiences       [][]int64 // för varje rad i posted och deleted, i den ordningen de kom
	events          []ProjectEvent
	eventAudiences  [][]int64
	disabled        []int64
	changed         []int64
	removedKeys     []string
	channelChanges  int
	boardChanges    int
	edited          []Message
	repos           map[int64]bool // arkiv som finns
	repoError       error          // nästa Create eller Delete misslyckas
}

func (r *recorder) MessagePosted(m Message, to []int64) {
	r.posted, r.audiences = append(r.posted, m), append(r.audiences, to)
}
func (r *recorder) MessageDeleted(m Message, to []int64) {
	r.deleted, r.audiences = append(r.deleted, m), append(r.audiences, to)
}
func (r *recorder) ProjectEvent(e ProjectEvent, to []int64) {
	r.events, r.eventAudiences = append(r.events, e), append(r.eventAudiences, to)
}
func (r *recorder) MessageChanged(m Message, _ []int64) { r.edited = append(r.edited, m) }
func (r *recorder) BoardChanged()                       { r.boardChanges++ }
func (r *recorder) ChannelsChanged()                    { r.channelChanges++ }
func (r *recorder) AccountChanged(id int64)             { r.changed = append(r.changed, id) }
func (r *recorder) AccountDisabled(id int64)            { r.disabled = append(r.disabled, id) }
func (r *recorder) KeyRemoved(fp string)                { r.removedKeys = append(r.removedKeys, fp) }

func (r *recorder) Create(id int64) error {
	if r.repoError != nil {
		return r.repoError
	}
	r.repos[id] = true
	return nil
}

func (r *recorder) Delete(id int64) error {
	if r.repoError != nil {
		return r.repoError
	}
	delete(r.repos, id)
	return nil
}

type fixture struct {
	*Core
	t     *testing.T
	rec   *recorder
	clock time.Time
	sysop Account
	vault Vault
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &fixture{t: t, rec: &recorder{repos: map[int64]bool{}}, clock: time.Unix(1_800_000_000, 0)}
	f.vault, _ = vault.New(make([]byte, 32))
	f.Core = New(db, Options{Notifier: f.rec, Repos: f.rec, ProjectsPerAccount: 3, MembersPerProject: 3, Vault: f.vault})
	f.Core.now = func() time.Time { return f.clock }
	f.sysop, err = f.CreateSysop("Stefan", newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func newKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// member bjuder in och registrerar en medlem.
func (f *fixture) member(name string) (Account, ssh.PublicKey) {
	f.t.Helper()
	code, err := f.CreateInvite(f.sysop.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	key := newKey(f.t)
	a, err := f.Register(code, name, key)
	if err != nil {
		f.t.Fatal(err)
	}
	return a, key
}

func (f *fixture) general() int64 {
	f.t.Helper()
	chans, err := f.Channels(f.sysop.ID)
	if err != nil || len(chans) == 0 {
		f.t.Fatalf("kanaler: %v, %v", chans, err)
	}
	return chans[0].ID
}

func (f *fixture) post(who Account, channel int64, text string) Message {
	f.t.Helper()
	m, err := f.Post(who.ID, channel, text)
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

func wantErr(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("fel = %v, vill ha %v", got, want)
	}
}

// --- Konton och nycklar ---

func TestLoginGoesByKeyOnly(t *testing.T) {
	f := newFixture(t)
	åsa, key := f.member("Åsa")

	got, err := f.Login(key)
	if err != nil || got.ID != åsa.ID || got.Role != RoleMember {
		t.Fatalf("Login = %+v, %v", got, err)
	}
	_, err = f.Login(newKey(t))
	wantErr(t, err, ErrUnknownKey)
}

func TestNames(t *testing.T) {
	f := newFixture(t)
	f.member("Åsa")

	for _, bad := range []string{"", "x", "sjuttonteckenlångt", "med mellanslag", "röd\x1b[31m", "иван", "a/b"} {
		code, _ := f.CreateInvite(f.sysop.ID)
		_, err := f.Register(code, bad, newKey(t))
		wantErr(t, err, ErrBadName)
		// En misslyckad registrering får inte förbruka koden.
		if _, err := f.CheckCode(code); err != nil {
			t.Fatalf("koden förbrukades av namnet %q", bad)
		}
	}
	for _, same := range []string{"åsa", "ÅSA", "A\u030asa"} {
		code, _ := f.CreateInvite(f.sysop.ID)
		_, err := f.Register(code, same, newKey(t))
		wantErr(t, err, ErrNameTaken)
	}
	code, _ := f.CreateInvite(f.sysop.ID)
	if a, err := f.Register(code, " Örjan_2 ", newKey(t)); err != nil || a.Name != "Örjan_2" {
		t.Fatalf("Register = %+v, %v", a, err)
	}
}

func TestSeveralKeysPerAccount(t *testing.T) {
	f := newFixture(t)
	åsa, first := f.member("Åsa")

	code, err := f.CreateKeyCode(åsa.ID)
	if err != nil {
		t.Fatal(err)
	}
	if kind, err := f.CheckCode(code); err != nil || kind != CodeKey {
		t.Fatalf("CheckCode = %v, %v", kind, err)
	}
	// En nyckelkod kan inte användas för att skapa ett nytt konto.
	_, err = f.Register(code, "Tjuv", newKey(t))
	wantErr(t, err, ErrBadCode)

	second := newKey(t)
	if a, err := f.AddKeyWithCode(code, second); err != nil || a.ID != åsa.ID {
		t.Fatalf("AddKeyWithCode = %+v, %v", a, err)
	}
	for _, key := range []ssh.PublicKey{first, second} {
		if a, err := f.Login(key); err != nil || a.ID != åsa.ID {
			t.Fatalf("Login = %+v, %v", a, err)
		}
	}
	// Koden gäller bara en gång.
	_, err = f.AddKeyWithCode(code, newKey(t))
	wantErr(t, err, ErrBadCode)

	// En nyckel kan bara höra till ett konto.
	code, _ = f.CreateInvite(f.sysop.ID)
	_, err = f.Register(code, "Bo", second)
	wantErr(t, err, ErrKeyInUse)

	keys, err := f.Keys(åsa.ID)
	if err != nil || len(keys) != 2 {
		t.Fatalf("Keys = %v, %v", keys, err)
	}
	// Man kan bara ta bort sina egna nycklar, och aldrig den sista.
	wantErr(t, f.RemoveKey(f.sysop.ID, keys[0].ID), ErrNotFound)
	if err := f.RemoveKey(åsa.ID, keys[0].ID); err != nil {
		t.Fatal(err)
	}
	if len(f.rec.removedKeys) != 1 || f.rec.removedKeys[0] != Fingerprint(first) {
		t.Fatalf("sessioner med nyckeln bröts inte: %v", f.rec.removedKeys)
	}
	_, err = f.Login(first)
	wantErr(t, err, ErrUnknownKey)
	wantErr(t, f.RemoveKey(åsa.ID, keys[1].ID), ErrLastKey)
}

// --- Koder ---

func TestInviteCodes(t *testing.T) {
	f := newFixture(t)

	code, err := f.CreateInvite(f.sysop.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Koden får inte ligga i klartext i databasen.
	var stored string
	f.db.QueryRow(`SELECT code_hash FROM invite_codes`).Scan(&stored)
	if stored == "" || stored == code || strings.Contains(stored, strings.ReplaceAll(code, "-", "")) {
		t.Fatalf("koden är inte hashad: %q", stored)
	}

	_, err = f.CheckCode("FEL00-FEL00-FEL00-FEL00")
	wantErr(t, err, ErrBadCode)

	// Gemener och utan bindestreck ska gå lika bra.
	sloppy := strings.ToLower(strings.ReplaceAll(code, "-", " "))
	if kind, err := f.CheckCode(sloppy); err != nil || kind != CodeInvite {
		t.Fatalf("CheckCode = %v, %v", kind, err)
	}
	if _, err := f.Register(sloppy, "Åsa", newKey(t)); err != nil {
		t.Fatal(err)
	}
	// Gäller en gång.
	_, err = f.Register(code, "Bo", newKey(t))
	wantErr(t, err, ErrBadCode)
}

func TestInviteCodeExpires(t *testing.T) {
	f := newFixture(t)
	code, _ := f.CreateInvite(f.sysop.ID)

	f.clock = f.clock.Add(CodeLifetime - time.Minute)
	if _, err := f.CheckCode(code); err != nil {
		t.Fatalf("koden ska gälla i sju dagar: %v", err)
	}
	f.clock = f.clock.Add(2 * time.Minute)
	_, err := f.Register(code, "Åsa", newKey(t))
	wantErr(t, err, ErrBadCode)
}

func TestServerInvite(t *testing.T) {
	f := newFixture(t)
	code, err := f.CreateInviteFromServer()
	if err != nil {
		t.Fatal(err)
	}
	if a, err := f.Register(code, "Åsa", newKey(t)); err != nil || a.Role != RoleMember {
		t.Fatalf("Register = %+v, %v", a, err)
	}
}

// --- Roller ---

func TestMembersCannotDoSysopThings(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")
	bo, _ := f.member("Bo")
	m := f.post(bo, f.general(), "hej")

	_, err := f.CreateInvite(åsa.ID)
	wantErr(t, err, ErrForbidden)
	_, err = f.OpenInvites(åsa.ID)
	wantErr(t, err, ErrForbidden)
	_, err = f.Accounts(åsa.ID)
	wantErr(t, err, ErrForbidden)
	_, err = f.AuditLog(åsa.ID, 10)
	wantErr(t, err, ErrForbidden)
	_, err = f.CreateChannel(åsa.ID, "hemligt", "")
	wantErr(t, err, ErrForbidden)
	wantErr(t, f.DisableAccount(åsa.ID, bo.ID, ""), ErrForbidden)
	wantErr(t, f.EnableAccount(åsa.ID, bo.ID), ErrForbidden)
	wantErr(t, f.DeleteMessage(åsa.ID, m.ID), ErrForbidden)

	// Inget av försöken får ha haft någon verkan.
	if got, _ := f.Account(bo.ID); got.Disabled {
		t.Fatal("Bo blev avstängd av en medlem")
	}
	if h, _ := f.History(bo.ID, f.general(), 0, 10); len(h) != 1 || h[0].Deleted {
		t.Fatalf("raden togs bort av en medlem: %+v", h)
	}
}

func TestDisableAccount(t *testing.T) {
	f := newFixture(t)
	åsa, key := f.member("Åsa")
	general := f.general()

	wantErr(t, f.DisableAccount(f.sysop.ID, f.sysop.ID, ""), ErrSelf)
	if err := f.DisableAccount(f.sysop.ID, åsa.ID, "spam"); err != nil {
		t.Fatal(err)
	}
	if len(f.rec.disabled) != 1 || f.rec.disabled[0] != åsa.ID {
		t.Fatalf("pågående sessioner bröts inte: %v", f.rec.disabled)
	}
	// Ett avstängt konto kommer inte in och kan inte göra något, inte
	// ens från en session som redan var igång.
	_, err := f.Login(key)
	wantErr(t, err, ErrDisabled)
	_, err = f.Post(åsa.ID, general, "hallå?")
	wantErr(t, err, ErrDisabled)
	_, err = f.History(åsa.ID, general, 0, 10)
	wantErr(t, err, ErrDisabled)
	_, err = f.CreateKeyCode(åsa.ID)
	wantErr(t, err, ErrDisabled)

	if err := f.EnableAccount(f.sysop.ID, åsa.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Login(key); err != nil {
		t.Fatal(err)
	}
}

func TestDisabledSysopLosesPowers(t *testing.T) {
	f := newFixture(t)
	other, err := f.CreateSysop("Vera", newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.DisableAccount(f.sysop.ID, other.ID, ""); err != nil {
		t.Fatal(err)
	}
	_, err = f.CreateInvite(other.ID)
	wantErr(t, err, ErrDisabled)
}

func TestSysopActionsAreLogged(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")
	m := f.post(åsa, f.general(), "olämpligt")
	f.DeleteMessage(f.sysop.ID, m.ID)
	f.DisableAccount(f.sysop.ID, åsa.ID, "spam")

	log, err := f.AuditLog(f.sysop.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for i := len(log) - 1; i >= 0; i-- {
		actions = append(actions, log[i].Actor+":"+log[i].Action)
	}
	got := strings.Join(actions, " ")
	want := "servern:account.create_sysop Stefan:invite.create Åsa:account.register Stefan:message.delete Stefan:account.disable"
	if got != want {
		t.Fatalf("logg:\n  fick %s\n  ville %s", got, want)
	}
	if log[0].Target != "Åsa" || log[0].Detail != "spam" {
		t.Fatalf("avstängningen loggades som %+v", log[0])
	}
}

// --- Chatt ---

func TestPostAndHistory(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")
	general := f.general()

	f.post(åsa, general, "ett")
	f.clock = f.clock.Add(time.Minute)
	f.post(f.sysop, general, "  två\x1b[2J \u202e ")
	f.post(åsa, general, "tre")

	h, err := f.History(åsa.ID, general, 0, 2)
	if err != nil || len(h) != 2 {
		t.Fatalf("History = %+v, %v", h, err)
	}
	if h[0].Body != "två[2J" || h[0].Author != "Stefan" || h[1].Body != "tre" {
		t.Fatalf("fel rader eller orensad text: %+v", h)
	}
	// Bläddra bakåt.
	older, _ := f.History(åsa.ID, general, h[0].ID, 10)
	if len(older) != 1 || older[0].Body != "ett" {
		t.Fatalf("äldre = %+v", older)
	}
	if len(f.rec.posted) != 3 || f.rec.posted[1].Body != "två[2J" {
		t.Fatalf("utskick = %+v", f.rec.posted)
	}
}

func TestPostRules(t *testing.T) {
	f := newFixture(t)
	f.Core.opts.ChatMaxLength = 10
	f.Core.opts.ChatRate = limits.NewRate(2, 10*time.Second)
	f.Core.opts.ChatRate.Now = func() time.Time { return f.clock }
	åsa, _ := f.member("Åsa")
	bo, _ := f.member("Bo")
	general := f.general()

	_, err := f.Post(åsa.ID, general, " \x1b\t ")
	wantErr(t, err, ErrEmptyMessage)
	_, err = f.Post(åsa.ID, general, "åäöåäöåäöåä") // 11 tecken
	wantErr(t, err, ErrTooLong)
	_, err = f.Post(åsa.ID, 999, "hej")
	wantErr(t, err, ErrNotFound)
	if _, err := f.Post(åsa.ID, general, "åäöåäöåäöå"); err != nil { // 10 tecken, 20 byte
		t.Fatal(err)
	}

	// Kanalen fanns inte räknades ovan, så det här är den tredje raden.
	_, err = f.Post(åsa.ID, general, "för fort")
	wantErr(t, err, ErrTooFast)
	// Gränsen är per konto.
	f.post(bo, general, "hej")
	f.clock = f.clock.Add(11 * time.Second)
	f.post(åsa, general, "igen")
}

func TestDeleteMessage(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")
	general := f.general()
	m := f.post(åsa, general, "hemligt lösenord")

	if err := f.DeleteMessage(f.sysop.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	wantErr(t, f.DeleteMessage(f.sysop.ID, m.ID), ErrNotFound)

	// Texten lämnas inte ut till någon, inte heller till sysop.
	for _, who := range []Account{åsa, f.sysop} {
		h, _ := f.History(who.ID, general, 0, 10)
		if len(h) != 1 || !h[0].Deleted || h[0].Body != "" {
			t.Fatalf("History = %+v", h)
		}
	}
	if len(f.rec.deleted) != 1 || f.rec.deleted[0].ID != m.ID || f.rec.deleted[0].Body != "" {
		t.Fatalf("utskick = %+v", f.rec.deleted)
	}
}

func TestChannels(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")

	ch, err := f.CreateChannel(f.sysop.ID, "#Kodsnack", "Om \x1b[1mkod")
	if err != nil || ch.Name != "kodsnack" || ch.Topic != "Om [1mkod" {
		t.Fatalf("CreateChannel = %+v, %v", ch, err)
	}
	_, err = f.CreateChannel(f.sysop.ID, "KODSNACK", "")
	wantErr(t, err, ErrNameTaken)
	_, err = f.CreateChannel(f.sysop.ID, "två ord", "")
	wantErr(t, err, ErrBadName)

	chans, _ := f.Channels(åsa.ID)
	if len(chans) != 2 || chans[0].Name != "allmänt" || chans[1].Name != "kodsnack" {
		t.Fatalf("Channels = %+v", chans)
	}
	f.post(åsa, ch.ID, "först!")
	if h, _ := f.History(åsa.ID, f.general(), 0, 10); len(h) != 0 {
		t.Fatalf("raden hamnade i fel kanal: %+v", h)
	}
}

// --- Sedan sist ---

func TestSinceLast(t *testing.T) {
	f := newFixture(t)
	general := f.general()
	f.post(f.sysop, general, "gammalt, före Åsas tid")
	åsa, _ := f.member("Åsa")
	bo, _ := f.member("Bo")

	// Ett nytt konto har inget "sedan sist": historiken är inte ny.
	if news, err := f.SinceLast(åsa.ID, 3); err != nil || len(news) != 0 {
		t.Fatalf("nytt konto: %+v, %v", news, err)
	}

	f.post(bo, general, "ett")
	f.post(åsa, general, "mitt eget")
	borttagen := f.post(bo, general, "tas bort")
	f.post(bo, general, "två")
	f.post(f.sysop, general, "tre")
	sista := f.post(bo, general, "fyra")
	f.DeleteMessage(f.sysop.ID, borttagen.ID)

	news, err := f.SinceLast(åsa.ID, 3)
	if err != nil || len(news) != 1 {
		t.Fatalf("SinceLast = %+v, %v", news, err)
	}
	n := news[0]
	// Egna och borttagna rader räknas inte.
	if n.Channel.Name != "allmänt" || n.Unread != 4 {
		t.Fatalf("olästa = %d i %s, vill ha 4", n.Unread, n.Channel.Name)
	}
	var bodies []string
	for _, m := range n.Latest {
		bodies = append(bodies, m.Body)
	}
	if got := strings.Join(bodies, ","); got != "två,tre,fyra" {
		t.Fatalf("senaste = %s", got)
	}

	// Bo har skrivit det mesta själv och ser bara de andras rader.
	if news, _ := f.SinceLast(bo.ID, 3); len(news) != 1 || news[0].Unread != 2 {
		t.Fatalf("Bo: %+v", news)
	}

	// När Åsa har läst kanalen finns inget nytt.
	if err := f.MarkRead(åsa.ID, general, sista.ID); err != nil {
		t.Fatal(err)
	}
	if news, _ := f.SinceLast(åsa.ID, 3); len(news) != 0 {
		t.Fatalf("efter läsning: %+v", news)
	}

	// Märket flyttas aldrig bakåt (en annan enhet kan ligga efter).
	f.MarkRead(åsa.ID, general, 1)
	if news, _ := f.SinceLast(åsa.ID, 3); len(news) != 0 {
		t.Fatalf("märket flyttades bakåt: %+v", news)
	}

	f.post(bo, general, "fem")
	if news, _ := f.SinceLast(åsa.ID, 3); len(news) != 1 || news[0].Unread != 1 || news[0].Latest[0].Body != "fem" {
		t.Fatalf("efter ny rad: %+v", news)
	}
}

func TestSinceLastPerChannel(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")
	bo, _ := f.member("Bo")
	general := f.general()
	// En kanal som skapas efter kontot: allt i den är nytt.
	kod, _ := f.CreateChannel(f.sysop.ID, "kod", "")

	a := f.post(bo, general, "i allmänt")
	f.post(bo, kod.ID, "i kod")
	f.post(bo, kod.ID, "mer i kod")

	f.MarkRead(åsa.ID, general, a.ID)
	news, err := f.SinceLast(åsa.ID, 3)
	if err != nil || len(news) != 1 || news[0].Channel.Name != "kod" || news[0].Unread != 2 {
		t.Fatalf("SinceLast = %+v, %v", news, err)
	}
}

func TestHideTypingIsSavedOnTheAccount(t *testing.T) {
	f := newFixture(t)
	if f.sysop.HideTyping {
		t.Fatal("skrivandet ska synas som standard")
	}
	if got, err := f.SetHideTyping(f.sysop.ID, true); err != nil || !got.HideTyping {
		t.Fatalf("SetHideTyping: %+v, %v", got, err)
	}
	if got, err := f.Account(f.sysop.ID); err != nil || !got.HideTyping {
		t.Fatalf("valet sparades inte: %+v, %v", got, err)
	}
}
