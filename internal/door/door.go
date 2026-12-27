// Package door är vägen in för program som körs inifrån Kodbox men
// inte är en del av det: "doors" i gammal BBS-mening, och senare
// terminaler i isolerade containrar.
//
// Kodbox vet bara en sak om ett sådant program: det får sessionens
// terminal en stund och lämnar tillbaka den. Hur programmet körs är
// dess egen sak. Det kan vara Go-kod i samma process, ett eget program
// under en PTY eller något som startas i en container. När det är klart
// kommer användaren tillbaka till Kodbox där den var.
//
// Det som ska överleva att Kodbox uppdateras måste leva utanför
// programmet bakom växeln, till exempel i en container som
// Program.Run bara ansluter till. Kodbox avbryter Run vid en omstart
// och användaren hamnar i listan över doors igen.
package door

import (
	"context"
	"errors"
	"io"
	"regexp"
	"sync"
)

type Window struct{ Width, Height int }

// Terminal är användarens terminal under tiden programmet kör. In ger
// tangenttryckningarna som de kommer, Out går rakt till skärmen.
type Terminal struct {
	In     io.Reader
	Out    io.Writer
	Term   string        // klientens TERM
	Size   Window        // storleken när programmet startar
	Resize <-chan Window // nya storlekar; bara den senaste är intressant
}

// Caller är den som startar programmet. Kodbox har redan kontrollerat
// att kontot får använda doors.
type Caller struct {
	AccountID int64
	Name      string
	Sysop     bool
}

// Program är något som kan ta över en terminal.
//
// Run ska återvända när ctx avbryts: då har linjen brutits, kontot
// stängts av eller Kodbox håller på att startas om. Programmet ska
// behandla allt det läser från terminalen som opålitligt, och rensa
// text från andra användare innan den skrivs ut.
type Program interface {
	Run(ctx context.Context, who Caller, t Terminal) error
}

// Door är ett program med namn, så som det visas i menyn.
type Door struct {
	Key         string // kort namn, a–z, siffror och bindestreck
	Title       string
	Description string
	Program     Program
}

var keyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Registry är de doors som finns på servern.
type Registry struct {
	mu    sync.Mutex
	doors []Door
}

func NewRegistry() *Registry { return &Registry{} }

// Add lägger till en door. Ordningen de läggs till i är ordningen de
// visas i.
func (r *Registry) Add(d Door) error {
	if !keyPattern.MatchString(d.Key) || d.Title == "" || d.Program == nil {
		return errors.New("en door behöver nyckel, titel och program")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.doors {
		if existing.Key == d.Key {
			return errors.New("det finns redan en door med nyckeln " + d.Key)
		}
	}
	r.doors = append(r.doors, d)
	return nil
}

func (r *Registry) List() []Door {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Door(nil), r.doors...)
}

func (r *Registry) Get(key string) (Door, bool) {
	for _, d := range r.List() {
		if d.Key == key {
			return d, true
		}
	}
	return Door{}, false
}
