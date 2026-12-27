package ormtornet

import (
	"encoding/json"

	"kodbox/internal/sanitize"
)

// Text är text från tornet, rensad från styrkoder när den läses in.
type Text string

func (t *Text) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*t = Text(sanitize.Line(s))
	return nil
}

// Faser och lägen, så som tornet skriver dem.
const (
	PhaseLobby = "lobby"
	PhasePlay  = "spel"
	PhaseEnd   = "slut"

	StatusIn   = "inne"
	StatusOut  = "ute"
	StatusLost = "forlorad"
	StatusDead = "dod"
	StatusNew  = "ny" // kom när vandringen redan var slut
)

// Dragen. Tornet kontrollerar dem; ett drag som inte går får ett svar.
const (
	ActNorth  = "N"
	ActEast   = "E"
	ActSouth  = "S"
	ActWest   = "W"
	ActWait   = "vanta"
	ActTake   = "ta"
	ActPull   = "dra"
	ActDrink  = "drick"
	ActAttack = "anfall"
)

// State är läget så som just den här vandraren får se det. Bara det som
// visas i Kodbox läses in; resten, som utseendet på webbens karta, hoppas
// över.
type State struct {
	You        int    `json:"you"`
	Size       int    `json:"size"`
	Phase      string `json:"phase"`
	Sun        int    `json:"sun"`
	SunMax     int    `json:"sunMax"`
	Round      int    `json:"round"`
	DeadlineMs int64  `json:"deadlineMs"`
	Paused     bool   `json:"paused"`
	Lobby      *struct {
		Tower      Text `json:"torn"`
		Difficulty Text `json:"svarighet"`
		SunRounds  int  `json:"solRundor"`
		VoteAI     bool `json:"aiRost"` // människorna röstar om hur många AI-spelare som är med
		AI         int  `json:"ai"`
		MaxAI      int  `json:"aiMax"`
	} `json:"lobby"`

	Action  string `json:"action"`
	HP      int    `json:"hp"`
	MaxHP   int    `json:"maxHp"`
	Potions int    `json:"potions"`
	Attack  int    `json:"kraft"`
	Defence int    `json:"forsvar"`
	Fight   *struct {
		You   string `json:"du"`
		Them  string `json:"den"`
		Weary bool   `json:"trott"`
	} `json:"strid"`
	Foe      Text    `json:"motstandare"`
	Class    *Class  `json:"klass"`
	Offer    []Class `json:"erbjudande"` // klasserna att önska i lobbyn
	Items    []Item  `json:"foremal"`
	MaxItems int     `json:"maxForemal"`

	Stuck     int  `json:"stuck"`
	Cellar    int  `json:"cellar"`
	Poison    int  `json:"poison"`
	Dark      int  `json:"dark"`
	DarkDoors bool `json:"morkerDorrar"` // kartritaren ser dörrarna i sitt rum också i mörkret
	Gaze      int  `json:"blick"`
	Bounty    int  `json:"skottpeng"`
	Whetted   int  `json:"slipad"`
	Skin      int  `json:"skinnet"`
	Pull      Text `json:"dra"` // guldet hos den man kan dra tillbaka, tomt om ingen
	SleepText Text `json:"sleepText"`

	Monsters []Monster `json:"monsters"`
	Players  []Player  `json:"players"`
	Rooms    []Room    `json:"rooms"`
	Results  []Result  `json:"results"`

	// Bara i slutet, och Journey också för den som har dött.
	Journey  *Journey `json:"vandring"`
	Epilogue []struct {
		Text Text `json:"text"`
	} `json:"epilog"`
	Books  []Story  `json:"guldbok"`
	People []Person `json:"vandrarna"`
	Replay *Replay  `json:"repris"`
}

// Person är raden om en vandrare i slutet: titeln och den största stunden.
type Person struct {
	Name   Text `json:"namn"`
	Title  Text `json:"titel"`
	Moment Text `json:"stund"`
}

// Replay är hela vandringen igen: var alla stod innan den började, efter
// varje runda och när den var slut.
type Replay struct {
	Size   int    `json:"storlek"`
	Rooms  []Room `json:"rum"`
	People []struct {
		Name Text `json:"namn"`
		Slot int  `json:"slot"`
	} `json:"vandrare"`
	Frames   [][]ReplayStep `json:"rundor"` // en ReplayStep för var och en i People
	Chambers []struct {     // var skattkammaren låg, från rundan From
		X    int `json:"x"`
		Y    int `json:"y"`
		From int `json:"fran"`
	} `json:"kammare"`
	Wakes []int `json:"vaknar"` // rundorna då ormen vaknade
}

type ReplayStep struct {
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Status string `json:"s"`
	Gold   int    `json:"g"`
	Cellar bool   `json:"v"`
}

func (r *Replay) valid() bool {
	if r.Size <= 0 || r.Size > 99 || len(r.Frames) == 0 || len(r.People) == 0 {
		return false
	}
	for _, frame := range r.Frames {
		if len(frame) != len(r.People) {
			return false
		}
	}
	return true
}

// Class är en klass som en vandrare kan ha.
type Class struct {
	ID       string `json:"id"`
	Name     Text   `json:"namn"`
	About    Text   `json:"beskrivning"`
	Strength Text   `json:"styrka"`
	Weakness Text   `json:"svaghet"`
	Attack   int    `json:"kraft"`
	Defence  int    `json:"forsvar"`
	Potions  int    `json:"drycker"`
	Mine     bool   `json:"din"`    // den egna, eller ens önskan i lobbyn
	Wished   int    `json:"onskas"` // hur många som önskar den
}

// Item är ett föremål i väskan.
type Item struct {
	Name    Text `json:"namn"`
	About   Text `json:"beskrivning"`
	Attack  int  `json:"kraft"`
	Defence int  `json:"forsvar"`
	Cursed  bool `json:"forbannad"`
}

// Journey är den egna vandringen, runda för runda.
type Journey struct {
	Rounds []struct {
		Round int  `json:"runda"`
		To    int  `json:"till"` // sista rundan, när flera tysta har slagits ihop
		Room  Text `json:"rum"`
		Here  Text `json:"har"`
		Heard Text `json:"hor"`
		Tower bool `json:"tornet"` // tornet styrde vandraren
		Lines []struct {
			Text Text `json:"text"`
		} `json:"rader"`
		Cards []Card `json:"kort"`
	} `json:"rundor"`
	Death Text `json:"dod"`
	Stats Text `json:"siffror"`
}

// Story är en vandrares bok i slutet: berättelsen, och hur guldet ändrades.
type Story struct {
	Name  Text `json:"namn"`
	Parts []struct {
		Text  Text  `json:"text"`
		Round int   `json:"runda"`
		Card  *Card `json:"kort"`
	} `json:"berattelse"`
	Gold []struct {
		Round  int  `json:"runda"`
		Text   Text `json:"text"`
		Amount int  `json:"guld"`
		Total  int  `json:"summa"`
	} `json:"rader"`
}

type Monster struct {
	Name  Text `json:"name"`
	Glyph Text `json:"glyph"`
	X     int  `json:"x"`
	Y     int  `json:"y"`
	HP    int  `json:"hp"`
	MaxHP int  `json:"maxHp"`
}

type Player struct {
	ID       int    `json:"id"`
	Name     Text   `json:"name"`
	Slot     int    `json:"slot"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Status   string `json:"status"` // tomt när man inte vet
	Ready    bool   `json:"ready"`
	Online   bool   `json:"online"`
	Bot      bool   `json:"bot"`
	AI       bool   `json:"ai"` // tornet styr medan människan är borta
	Hidden   bool   `json:"hidden"`
	Treasure int    `json:"treasure"`
	Class    Text   `json:"klass"`
}

// Room är ett rum på den egna kartan.
type Room struct {
	X         int     `json:"x"`
	Y         int     `json:"y"`
	Doors     [4]bool `json:"d"` // norr, öster, söder, väster
	Kind      string  `json:"k"`
	Exit      int     `json:"exit"` // väderstrecket för porten ut, -1 om ingen
	Shut      bool    `json:"stangd"`
	Mark      Text    `json:"mark"` // spåret efter en fälla
	Chest     bool    `json:"kista"`
	Bowl      bool    `json:"skal"`
	Hide      string  `json:"gom"` // "tom" att gömma i, "ditt" med eget guld
	Collapsed bool    `json:"rasat"`
}

// Chamber säger om rummet är skattkammaren.
func (r Room) Chamber() bool { return r.Kind == "kammare" }

type Result struct {
	Name     Text   `json:"name"`
	Treasure int    `json:"treasure"`
	Status   string `json:"status"`
	Winner   bool   `json:"winner"`
	AI       bool   `json:"ai"`
	Place    int    `json:"plats"`  // 0 när ingen kom ut
	Saved    bool   `json:"sakert"` // kom inte ut igen, men har guld säkert ute
}

// Me är den egna vandraren.
func (s State) Me() (Player, bool) {
	for _, p := range s.Players {
		if p.ID == s.You {
			return p, true
		}
	}
	return Player{}, false
}

// Blind säger om vandraren står i mörker och inte ser rummets dörrar.
func (s State) Blind() bool { return s.Dark > 0 && !s.DarkDoors }

// valid kontrollerar det som annars kunde göra kartan orimligt stor.
func (s State) valid() bool { return s.Size > 0 && s.Size <= 99 }

// Card är ett spelkort: något som hände vandraren.
type Card struct {
	Title Text `json:"rubrik"`
	Text  Text `json:"text"`
	Big   bool `json:"stor"` // ska synas stort
}

// Händelserna från ett torn, förutom State.
type (
	// RoomSeen är det vandraren ser i sitt rum. Stayed: hen står kvar, och
	// Here säger bara det som har ändrats medan Now är allt som syns.
	RoomSeen struct {
		Text   Text `json:"text"`
		Here   Text `json:"har"`
		Now    Text `json:"nu"`
		Heard  Text `json:"hor"`
		Stayed bool `json:"kvar"`
	}
	// Round är vad som hände vandraren i en runda.
	Round struct {
		Round int `json:"round"`
		Lines []struct {
			Text Text `json:"text"`
		} `json:"lines"`
		Cards []Card `json:"kort"`
	}
	// Shown är ett kort som kommer genast, utanför rundans. Big: det ska
	// synas stort. Wakes: ormen vaknade.
	Shown struct {
		Card       Card
		Big, Wakes bool
	}
	// Answer är svaret på ett drag som inte blev av. Next: det gäller
	// nästa runda.
	Answer struct {
		Text Text `json:"text"`
		Next bool `json:"nasta"`
	}
	// Notice är ett besked om de andra eller tornet. Stay: det gäller tills
	// nästa, och ett tomt tar bort det.
	Notice struct {
		Text Text `json:"text"`
		Stay bool `json:"kvar"`
	}
	// Lost: förbindelsen bröts, och försöks igen.
	Lost struct{}
	// Ended: det går inte att vara kvar i tornet. Inget mer kommer.
	Ended struct{ Reason string }
)

// decode gör om ett meddelande från tornet till en händelse, eller nil för
// det som Kodbox inte visar, som ljud.
func decode(raw []byte) any {
	var head struct {
		T string `json:"t"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return nil
	}
	switch head.T {
	case "state":
		if s, ok := read[State](raw); ok && s.valid() {
			if s.Replay != nil && !s.Replay.valid() {
				s.Replay = nil
			}
			return s
		}
	case "rum":
		return orNil(read[RoomSeen](raw))
	case "runda":
		return orNil(read[Round](raw))
	case "svar":
		return orNil(read[Answer](raw))
	case "besked":
		return orNil(read[Notice](raw))
	case "vandring":
		if m, ok := read[struct {
			Vandring *Journey `json:"vandring"`
		}](raw); ok && m.Vandring != nil {
			return *m.Vandring
		}
	case "kort", "storkort", "intrade":
		if m, ok := read[struct {
			Kort Card `json:"kort"`
		}](raw); ok {
			return Shown{Card: m.Kort, Big: head.T != "kort"}
		}
	case "vaknar":
		if m, ok := read[struct {
			Namn Text `json:"namn"`
			Text Text `json:"text"`
		}](raw); ok {
			return Shown{Card: Card{Title: m.Namn, Text: m.Text}, Big: true, Wakes: true}
		}
	case "stangt":
		return Ended{ErrClosed.Error()}
	case "error":
		if m, ok := read[struct {
			Text Text `json:"text"`
		}](raw); ok {
			return Ended{string(m.Text)}
		}
	case "version":
		if m, ok := read[struct {
			Protokoll int `json:"protokoll"`
		}](raw); ok && m.Protokoll != Protocol {
			return Ended{ErrProtocol.Error()}
		}
	}
	return nil
}

func read[T any](raw []byte) (T, bool) {
	var v T
	err := json.Unmarshal(raw, &v)
	return v, err == nil
}

func orNil[T any](v T, ok bool) any {
	if !ok {
		return nil
	}
	return v
}
