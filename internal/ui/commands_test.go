package ui

import (
	"strings"
	"testing"
)

func TestMatchingCommands(t *testing.T) {
	for _, test := range []struct {
		typed   string
		walking bool
		want    string
	}{
		{"hej", false, ""},
		{" /slant", false, ""},
		{"/etc/hosts", false, ""},
		{"/t", false, "/tärning 2t6|/torn"},
		{"/TAR", false, "/tärning 2t6"},
		{"/tä", false, "/tärning 2t6"},
		{"/rä", false, "/räkna 1250 * 1,25"},
		{"/ra", false, "/räkna 1250 * 1,25|/radera"},
		{"/t", true, "/ta|/tärning 2t6|/torn"},
		{"/python 2**", false, "/python 2**64"},
		{"/tär 2", false, ""}, // inget kommando heter så
		{"/kr", false, "/vinka /kram Cia"},
	} {
		var got []string
		for _, command := range matching(test.typed, test.walking) {
			got = append(got, command.example)
		}
		if strings.Join(got, "|") != test.want {
			t.Errorf("%q: %q, ville ha %q", test.typed, got, test.want)
		}
	}
	// Alla kommandon som finns ska gå att hitta.
	for _, names := range []map[string]bool{namesOf(emotes), namesOf(partyActs)} {
		for name := range names {
			if len(matching(name+" ", true)) == 0 {
				t.Errorf("%s saknas bland kommandona", name)
			}
		}
	}
}

func namesOf[V any](m map[string]V) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out
}
