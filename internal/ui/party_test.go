package ui

import (
	"encoding/json"
	"strings"
	"testing"

	"kodbox/internal/ormtornet"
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
