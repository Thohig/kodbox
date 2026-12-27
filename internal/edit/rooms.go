package edit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Key pekar ut en fil: projekt, gren och sökväg.
type Key struct {
	Project int64  `json:"project"`
	Branch  string `json:"branch"`
	Path    string `json:"path"`
}

// Room är ett dokument som är öppet för redigering, med det som behövs
// för att spara det.
type Room struct {
	*Doc
	Key Key

	mu        sync.Mutex
	base      string // filens hash i arkivet när texten lästes, tom för en ny fil
	crlf      bool   // filen hade Windows-radslut, som sätts tillbaka när den sparas
	saved     int64  // dokumentets version när det senast stämde med arkivet
	persisted int64  // versionen som ligger som utkast på disk, -1 om ingen
	users     int
	gone      bool // projektet är borttaget
}

// Base är filens hash i arkivet när texten lästes.
func (r *Room) Base() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.base
}

// Dirty säger om det finns ändringar som inte är sparade i arkivet.
func (r *Room) Dirty() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.Doc.Version() != r.saved
}

// Gone säger om projektet har tagits bort medan filen var öppen.
func (r *Room) Gone() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gone
}

// Content är texten så som den ska sparas i arkivet, och versionen den
// svarar mot.
func (r *Room) Content() (text string, version int64) {
	r.mu.Lock()
	crlf := r.crlf
	r.mu.Unlock()
	r.Doc.mu.Lock()
	text, version = r.Doc.text(), r.Doc.version
	r.Doc.mu.Unlock()
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text, version
}

// draft är ett osparat dokument så som det ligger på disk.
type draft struct {
	Key     Key       `json:"key"`
	Base    string    `json:"base"`
	CRLF    bool      `json:"crlf"`
	Text    string    `json:"text"`
	Editors []string  `json:"editors"`
	At      time.Time `json:"at"`
}

// Rooms håller reda på de dokument som är öppna och sparar osparade
// ändringar som utkast på disk. Utkasten gör att ingenting går förlorat
// när den sista lämnar en fil utan att spara, eller när programmet
// startas om.
type Rooms struct {
	dir string

	mu    sync.Mutex
	rooms map[Key]*Room
	stop  chan struct{}
	once  sync.Once
}

// NewRooms ger en samling som lägger utkast i mappen dir och skriver
// dem till disk med några sekunders mellanrum.
func NewRooms(dir string) *Rooms {
	rs := &Rooms{dir: dir, rooms: map[Key]*Room{}, stop: make(chan struct{})}
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				rs.Flush()
			case <-rs.stop:
				return
			}
		}
	}()
	return rs
}

// Close skriver alla utkast till disk och slutar skriva i bakgrunden.
func (rs *Rooms) Close() {
	rs.once.Do(func() { close(rs.stop) })
	rs.Flush()
}

func (rs *Rooms) file(key Key) string {
	sum := sha256.Sum256([]byte(key.Branch + "\x00" + key.Path))
	return filepath.Join(rs.dir, fmt.Sprint(key.Project), hex.EncodeToString(sum[:16])+".json")
}

func (rs *Rooms) readDraft(key Key) (draft, bool) {
	data, err := os.ReadFile(rs.file(key))
	if err != nil {
		return draft{}, false
	}
	var d draft
	if json.Unmarshal(data, &d) != nil || d.Key != key {
		return draft{}, false
	}
	return d, true
}

// Open öppnar filen för redigering. Finns den redan öppen får alla
// samma dokument. Annars används ett utkast om det finns ett, och i
// sista hand load, som läser filen ur arkivet. restored är sant om
// texten kommer från ett utkast.
func (rs *Rooms) Open(key Key, load func() (text, base string, err error)) (room *Room, restored bool, err error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if room := rs.rooms[key]; room != nil {
		room.users++
		return room, false, nil
	}
	room = &Room{Key: key, persisted: -1, users: 1}
	if d, ok := rs.readDraft(key); ok {
		room.Doc = NewDoc(d.Text)
		room.Doc.addEditors(d.Editors)
		room.base, room.crlf = d.Base, d.CRLF
		room.saved, room.persisted = -1, 0 // stämmer inte med arkivet, men ligger på disk
		restored = true
	} else {
		text, base, err := load()
		if err != nil {
			return nil, false, err
		}
		if strings.Contains(text, "\r\n") {
			room.crlf = true
			text = strings.ReplaceAll(text, "\r\n", "\n")
		}
		room.Doc, room.base = NewDoc(text), base
	}
	rs.rooms[key] = room
	return room, restored, nil
}

// Leave tar bort sessionen ur dokumentet. När den sista har lämnat
// släpps dokumentet ur minnet, och osparade ändringar blir kvar som
// utkast på disk.
func (rs *Rooms) Leave(room *Room, session int64) {
	room.Doc.Leave(session)
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if room.users--; room.users > 0 {
		return
	}
	rs.persist(room)
	if rs.rooms[room.Key] == room {
		delete(rs.rooms, room.Key)
	}
}

// persist skriver rummets utkast till disk om det har ändrats sedan
// sist, och tar bort utkastet om allt är sparat.
func (rs *Rooms) persist(room *Room) {
	room.mu.Lock()
	defer room.mu.Unlock()
	if room.gone {
		return
	}
	room.Doc.mu.Lock()
	text, version := room.Doc.text(), room.Doc.version
	room.Doc.mu.Unlock()
	file := rs.file(room.Key)
	if version == room.saved {
		if room.persisted >= 0 {
			os.Remove(file)
			room.persisted = -1
		}
		return
	}
	if version == room.persisted {
		return
	}
	data, err := json.Marshal(draft{Key: room.Key, Base: room.base, CRLF: room.crlf, Text: text, Editors: room.Doc.Editors(), At: time.Now()})
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(file), 0o700) != nil || os.WriteFile(file+".tmp", data, 0o600) != nil {
		return
	}
	if os.Rename(file+".tmp", file) == nil {
		room.persisted = version
	}
}

// Flush skriver alla osparade dokument till disk.
func (rs *Rooms) Flush() {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	for _, room := range rs.rooms {
		rs.persist(room)
	}
}

// MarkSaved antecknar att texten med den versionen nu finns i arkivet
// med hashen base.
func (rs *Rooms) MarkSaved(room *Room, version int64, base string) {
	room.mu.Lock()
	room.saved, room.base = version, base
	room.mu.Unlock()
	room.Doc.Saved()
	rs.mu.Lock()
	rs.persist(room)
	rs.mu.Unlock()
}

// Reset slänger ändringarna och byter texten mot den i arkivet.
func (rs *Rooms) Reset(room *Room, text, base string) {
	crlf := strings.Contains(text, "\r\n")
	if crlf {
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	room.Doc.Replace(text)
	rs.MarkSaved(room, room.Doc.Version(), base)
	room.mu.Lock()
	room.crlf = crlf
	room.mu.Unlock()
}

// Drafts listar filerna i projektet som har osparade ändringar, på disk
// eller i ett öppet dokument.
func (rs *Rooms) Drafts(project int64) []Key {
	found := map[Key]bool{}
	entries, _ := os.ReadDir(filepath.Join(rs.dir, fmt.Sprint(project)))
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(rs.dir, fmt.Sprint(project), e.Name()))
		var d draft
		if err == nil && json.Unmarshal(data, &d) == nil && d.Key.Project == project {
			found[d.Key] = true
		}
	}
	rs.mu.Lock()
	for key, room := range rs.rooms {
		if key.Project == project {
			found[key] = room.Dirty() && !room.Gone()
		}
	}
	rs.mu.Unlock()
	var keys []Key
	for key, dirty := range found {
		if dirty {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Branch != keys[j].Branch {
			return keys[i].Branch < keys[j].Branch
		}
		return keys[i].Path < keys[j].Path
	})
	return keys
}

// Unsaved ger innehållet i alla filer på grenen som har osparade
// ändringar, så som de skulle sparas.
func (rs *Rooms) Unsaved(project int64, branch string) map[string]string {
	texts := map[string]string{}
	for _, key := range rs.Drafts(project) {
		if key.Branch != branch {
			continue
		}
		rs.mu.Lock()
		if room := rs.rooms[key]; room != nil {
			texts[key.Path], _ = room.Content()
		} else if d, ok := rs.readDraft(key); ok {
			texts[key.Path] = d.Text
			if d.CRLF {
				texts[key.Path] = strings.ReplaceAll(d.Text, "\n", "\r\n")
			}
		}
		rs.mu.Unlock()
		if text := texts[key.Path]; text != "" && !strings.HasSuffix(text, "\n") {
			texts[key.Path] = text + "\n"
		}
	}
	return texts
}

// DropProject slänger alla utkast i ett projekt som tas bort. Dokument
// som är öppna markeras som borta.
func (rs *Rooms) DropProject(project int64) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	for key, room := range rs.rooms {
		if key.Project == project {
			room.mu.Lock()
			room.gone = true
			room.mu.Unlock()
			room.Doc.notify(0)
		}
	}
	os.RemoveAll(filepath.Join(rs.dir, fmt.Sprint(project)))
}
