// Package towertest är en liten tornväktare för testerna. Den talar samma
// språk som den riktiga men har bara ett torn, med en gång på tre rum, och
// nästan inga regler.
package towertest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/websocket"
)

const (
	Origin = "ssh://kodbox-test"
	Code   = "tornetskodtornetskod"
	Key    = "tornetsnyckeltornets"
)

type Server struct {
	URL string // adressen att ge klienten

	mu       sync.Mutex
	conns    map[*websocket.Conn]*wanderer
	seats    map[string]*wanderer // på märke
	phase    string
	round    int
	frames   []any // reprisen: var alla stod efter varje runda
	closed   bool
	Protocol int
	joins    []map[string]string
	acts     []string
	ai       int
}

type wanderer struct {
	id, x, gold int
	name        string
	action      string
	status      string
	wish        string
	ready       bool
}

func classes(wish string) []any {
	out := []any{}
	for _, id := range []string{"kartritaren", "vakten"} {
		out = append(out, map[string]any{"id": id, "namn": strings.ToUpper(id[:1]) + id[1:], "beskrivning": "Van vid mörka gångar.", "styrka": "Hittar rätt",
			"svaghet": "Fryser lätt", "kraft": 1, "forsvar": 2, "drycker": 1, "din": wish == id})
	}
	return out
}

func New(t *testing.T) *Server {
	s := &Server{conns: map[*websocket.Conn]*wanderer{}, seats: map[string]*wanderer{}, phase: "lobby", Protocol: 2}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ormtornet/torn", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		towers := []any{}
		if !s.closed {
			people := []any{}
			for _, p := range s.seats {
				people = append(people, map[string]string{"namn": p.name})
			}
			towers = append(towers, map[string]any{"kod": Code, "nyckel": Key, "namn": "Torn 1\x1b[2J", "fas": s.phase, "runda": s.round,
				"manniskor": len(s.seats), "ai": 2, "lediga": 6, "oppen": s.phase == "lobby", "vandrare": people})
		}
		reply(w, 200, map[string]any{"torn": towers, "plats": 19})
	})
	mux.HandleFunc("POST /ormtornet/nytt", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.closed, s.phase = false, "lobby"
		s.mu.Unlock()
		reply(w, 200, map[string]string{"kod": Code, "nyckel": Key})
	})
	mux.HandleFunc("GET /ormtornet/{code}/intro", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed || r.Header.Get("X-Ormtornet-Nyckel") != Key {
			reply(w, 410, map[string]string{"fel": "stangt"})
			return
		}
		reply(w, 200, map[string]string{})
	})
	mux.HandleFunc("GET /ormtornet/{code}/bok", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"klasser": classes(""), "varelser": []any{map[string]string{"rubrik": "Kristallspindeln", "text": "Något rör sig i taket.", "om": "Snabb men skör."}}})
	})
	mux.HandleFunc("GET /ormtornet/{code}/texter/spelarsidan.json", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"texter": map[string]string{"bok_grunder": "mal", "bok_mal_rubrik": "Målet", "bok_mal": "Kom ut före solnedgången.", "bok_varelser_inledning": "Varelserna i tornet."}})
	})
	mux.Handle("GET /ormtornet/{code}/ws", websocket.Server{Handler: s.serve})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != Origin {
			reply(w, 403, map[string]string{"fel": "origin"})
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { s.Drop(); srv.Close() })
	s.URL = srv.URL + "/ormtornet"
	return s
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// Drop bryter alla förbindelser, som när nätet hackar.
func (s *Server) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ws := range s.conns {
		ws.Close()
	}
}

// Ping frågar alla förbindelser om de lever, som det riktiga tornet gör.
func (s *Server) Ping() {
	s.mu.Lock()
	defer s.mu.Unlock()
	ping := websocket.Codec{Marshal: func(any) ([]byte, byte, error) { return nil, websocket.PingFrame, nil }}
	for ws := range s.conns {
		ping.Send(ws, nil)
	}
}

// Close stänger tornet för gott, med besked till dem som är där.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for ws := range s.conns {
		websocket.JSON.Send(ws, map[string]string{"t": "stangt"})
	}
}

// Joins är det som har skickats för att gå in, och Acts dragen.
func (s *Server) Joins() []map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]string(nil), s.joins...)
}

func (s *Server) Acts() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.acts, " ")
}

func (s *Server) serve(ws *websocket.Conn) {
	websocket.JSON.Send(ws, map[string]any{"t": "version", "version": "prov", "protokoll": s.Protocol})
	defer func() {
		s.mu.Lock()
		delete(s.conns, ws)
		s.mu.Unlock()
	}()
	if ws.Request().URL.Query().Get("nyckel") != Key {
		return
	}
	for {
		var m struct {
			T, Name, A, Sprak, Sida, Marke string
			M                              int
		}
		if websocket.JSON.Receive(ws, &m) != nil {
			return
		}
		s.mu.Lock()
		me := s.conns[ws]
		switch {
		case m.T == "join":
			s.joins = append(s.joins, map[string]string{"name": m.Name, "marke": m.Marke, "sida": m.Sida})
			if me = s.seats[m.Marke]; me == nil {
				names := []string{"Dagny Ekfot", "Orvar Stentorp", "Siv Grå"}
				me = &wanderer{id: len(s.seats) + 1, name: names[len(s.seats)%3], status: "inne"}
				s.seats[m.Marke] = me
			}
			s.conns[ws] = me
			websocket.JSON.Send(ws, map[string]any{"t": "besked", "text": "Tornet kallar dig " + me.name + "."})
		case me == nil:
		case m.T == "ready" && s.phase != "spel":
			me.ready = true
			all := true
			for _, p := range s.seats {
				all = all && p.ready
			}
			if all && s.phase == "lobby" {
				s.phase, s.round, s.frames = "spel", 1, nil
				s.note()
				for ws := range s.conns {
					websocket.JSON.Send(ws, map[string]any{"t": "intrade", "kort": map[string]string{"rubrik": "Du kliver in", "text": "Du är Kartritaren."}})
					websocket.JSON.Send(ws, map[string]any{"t": "rum", "text": "Ett välvt portrum.", "har": "Porten står öppen."})
				}
			} else if all {
				s.phase = "lobby"
			}
		case m.T == "onska":
			me.wish = m.Name
		case m.T == "ai":
			s.ai = m.M
		case m.T == "vandring":
			websocket.JSON.Send(ws, map[string]any{"t": "vandring", "vandring": journey()})
		case m.T == "act" && s.phase == "spel":
			s.act(ws, me, m.A)
		}
		for ws, p := range s.conns {
			websocket.JSON.Send(ws, s.state(p))
		}
		s.mu.Unlock()
	}
}

func (s *Server) act(ws *websocket.Conn, me *wanderer, a string) {
	s.acts = append(s.acts, a)
	if a == "N" || a == "S" || a == "W" && me.x == 0 && me.gold == 0 || a == "E" && me.x == 2 {
		websocket.JSON.Send(ws, map[string]string{"t": "svar", "text": "Där är bara mur."})
		return
	}
	me.action = a
	for _, p := range s.seats {
		if p.status == "inne" && p.action == "" {
			return // rundan väntar på de andra
		}
	}
	s.round++
	inside := 0
	for _, p := range s.seats {
		text := "Du väntar."
		switch p.action {
		case "E":
			p.x, text = p.x+1, "Du gick österut."
		case "W":
			if p.x == 0 {
				p.status, text = "ute", "Du är ute i dagsljuset."
			} else {
				p.x, text = p.x-1, "Du gick västerut."
			}
		case "ta":
			p.gold, text = p.gold+45, "Ormen sover: +45 guld"
		}
		p.action, p.ready = "", false
		if p.status == "inne" {
			inside++
		}
		for ws, o := range s.conns {
			if o == p {
				websocket.JSON.Send(ws, map[string]any{"t": "runda", "round": s.round - 1, "lines": []any{map[string]string{"text": text}}})
				websocket.JSON.Send(ws, map[string]any{"t": "rum", "text": "En hall med järnkrokar i taket.", "har": "Väggarna är varma här."})
			}
		}
	}
	s.note()
	if inside == 0 {
		s.phase = "slut"
	}
}

// people är vandrarna i den ordning de kom.
func (s *Server) people() []*wanderer {
	out := make([]*wanderer, len(s.seats))
	for _, p := range s.seats {
		out[p.id-1] = p
	}
	return out
}

func (s *Server) note() {
	frame := []any{}
	for _, p := range s.people() {
		frame = append(frame, map[string]any{"x": p.x, "y": 0, "s": p.status, "g": p.gold})
	}
	s.frames = append(s.frames, frame)
}

func (s *Server) state(me *wanderer) map[string]any {
	players, results := []any{}, []any{}
	for _, p := range s.seats {
		v := map[string]any{"id": p.id, "name": p.name, "slot": p.id - 1, "x": p.x, "y": 0, "status": p.status, "ready": p.ready, "online": true, "treasure": -1}
		if p == me {
			v["treasure"] = p.gold
		} else if p.x != me.x && s.phase == "spel" {
			v["hidden"], v["x"], v["y"], v["status"] = true, -1, -1, ""
		}
		players = append(players, v)
		results = append(results, map[string]any{"name": p.name, "treasure": p.gold, "status": p.status, "winner": p.gold > 0, "plats": 1})
	}
	rooms := []any{
		map[string]any{"x": 0, "y": 0, "d": [4]bool{false, true, false, false}, "k": "horn", "exit": 3},
		map[string]any{"x": 1, "y": 0, "d": [4]bool{false, true, false, true}, "k": "rum", "exit": -1, "mark": "╫"},
		map[string]any{"x": 2, "y": 0, "d": [4]bool{false, false, true, true}, "k": "kammare", "exit": -1},
	}
	st := map[string]any{"t": "state", "you": me.id, "size": 9, "phase": s.phase, "sun": 40 - s.round, "sunMax": 40, "round": s.round,
		"deadlineMs": 25000, "action": me.action, "hp": 5, "maxHp": 5, "potions": 1, "kraft": 1, "forsvar": 2, "players": players,
		"klass": map[string]string{"namn": "Kartritaren"}, "rooms": rooms, "monsters": []any{}}
	if me.x == 1 && s.phase == "spel" {
		st["monsters"] = []any{map[string]any{"name": "något blekt och mångbent", "glyph": "k", "x": 1, "y": 0, "hp": 2, "maxHp": 2}}
		st["strid"] = map[string]any{"du": "latt", "den": "ibland"}
	}
	if s.phase == "lobby" {
		st["rooms"] = []any{}
		st["erbjudande"] = classes(me.wish)
		st["lobby"] = map[string]any{"torn": "Torn 1", "aiRost": true, "ai": s.ai, "aiMax": 3, "svarighet": "Normal", "solRundor": 40}
	}
	if s.phase == "slut" {
		st["results"] = results
		st["epilog"] = []any{map[string]string{"text": "Så var det med den saken."}}
		st["guldbok"] = []any{map[string]any{"namn": me.name, "berattelse": []any{map[string]string{"text": "Hen gick in genom porten."},
			map[string]any{"text": "Ormen sov tungt.", "runda": 4, "kort": map[string]string{"rubrik": "En näve ur kammaren"}}},
			"rader": []any{map[string]any{"runda": 4, "text": "Skatten i kammaren", "guld": 45, "summa": 45}}}}
		st["vandring"] = journey()
		st["vandrarna"] = []any{map[string]string{"namn": me.name, "titel": "Skattsökaren", "stund": "Tog en näve ur kammaren."}}
		who := []any{}
		for _, p := range s.people() {
			who = append(who, map[string]any{"namn": p.name, "slot": p.id - 1})
		}
		st["repris"] = map[string]any{"storlek": 9, "rum": rooms, "vandrare": who, "rundor": s.frames,
			"kammare": []any{map[string]int{"x": 2, "y": 0, "fran": 0}}}
	}
	return st
}

func journey() map[string]any {
	return map[string]any{"siffror": "Du gick genom 3 rum.", "rundor": []any{
		map[string]any{"runda": 1, "rum": "En kal hall.", "rader": []any{map[string]string{"text": "Du gick österut."}}}}}
}
