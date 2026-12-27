package ui

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/core"
	"kodbox/internal/ormtornet"
	"kodbox/internal/party"
)

// I mörkret syns inga dörrar, utom för kartritaren.
func TestPartyWaysInTheDark(t *testing.T) {
	for _, test := range []struct{ state, want string }{
		{`"dark":0,"rooms":[{"x":1,"y":1,"d":[true,false,false,false],"exit":-1}]`, "/norr"},
		{`"dark":3,"rooms":[{"x":1,"y":1,"d":[false,false,false,false],"exit":-1}]`, "Mörkt, inga dörrar syns"},
		{`"dark":3,"morkerDorrar":true,"rooms":[{"x":1,"y":1,"d":[true,false,false,true],"exit":-1}]`, "/norr /väster"},
	} {
		var st ormtornet.State
		if err := json.Unmarshal([]byte(`{"you":1,"size":9,"players":[{"id":1,"x":1,"y":1,"status":"inne"}],`+test.state+`}`), &st); err != nil {
			t.Fatal(err)
		}
		if got := partyWays(st); got != test.want {
			t.Errorf("%s: %q, ville ha %q", test.state, got, test.want)
		}
		me, _ := st.Me()
		var text []string
		(&towerPlay{st: st}).now(me, func(line string) { text = append(text, line) })
		if says := strings.Contains(strings.Join(text, " "), "inga dörrar"); says != st.Blind() {
			t.Errorf("%s: spelets skärm säger %q", test.state, text)
		}
	}
}

// Rösterna står med namn, en rad per drag.
func TestPartyVotes(t *testing.T) {
	var st ormtornet.State
	if err := json.Unmarshal([]byte(`{"you":1,"phase":"spel","players":[{"id":1,"status":"inne"}]}`), &st); err != nil {
		t.Fatal(err)
	}
	votes := []party.Vote{
		{Act: ormtornet.ActEast, Names: []string{"Cia", "Dan"}},
		{Act: ormtornet.ActWait, Names: []string{"Bo"}},
		{Act: ormtornet.ActTake, Names: []string{"Eva"}},
	}
	ask := "Rösta om draget · /karta /vänta /drick"
	c := &chat{env: &env{account: core.Account{Name: "Bo"}}}
	for _, test := range []struct {
		view party.View
		rows int
		want []string
	}{
		{party.View{Votes: votes}, 3, []string{"▸ /öster 2: Cia, Dan", "  /vänta 1: Bo", "  /ta 1: Eva"}},
		{party.View{Votes: votes, Chosen: ormtornet.ActEast}, 2, []string{"✓ /öster 2: Cia, Dan", "  /vänta 1: Bo · /ta 1: Eva"}},
		{party.View{Votes: votes}, 1, []string{"▸ /öster 2: Cia, Dan · /vänta 1: Bo · /ta 1: Eva"}},
		{party.View{Last: votes[:2]}, 3, []string{"Förra: /öster Cia, Dan · /vänta Bo", ask}},
		{party.View{}, 3, []string{ask}},
	} {
		test.view.State, test.view.Got = st, true
		var got []string
		for _, line := range c.partyVotes(&test.view, test.rows) {
			got = append(got, ansi.Strip(line))
		}
		if !slices.Equal(got, test.want) {
			t.Errorf("%q, ville ha %q", got, test.want)
		}
	}
}
