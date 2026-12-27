package main

import (
	"fmt"
	"sort"
	"strings"
)

// räknaOrd visar en map: från en nyckel till ett värde.
func räknaOrd(text string) map[string]int {
	antal := map[string]int{}
	for _, ord := range strings.Fields(strings.ToLower(text)) {
		antal[ord]++ // ett ord som inte finns än räknas som 0
	}
	return antal
}

func visaSamlingar() {
	// En slice är en lista som kan växa.
	frukt := []string{"äpple", "banan"}
	frukt = append(frukt, "citron") // append ger en ny slice, spara den
	fmt.Println(frukt, "har", len(frukt), "delar")

	// [från:till] tar en del. Till räknas inte med.
	fmt.Println("de två första:", frukt[:2])

	// En del delar minne med originalet.
	del := frukt[:1]
	del[0] = "apelsin"
	fmt.Println("originalet ändrades också:", frukt)

	// make gör en slice med en viss längd.
	rutor := make([]int, 3)
	for i := range rutor {
		rutor[i] = i * i
	}
	fmt.Println(rutor)

	antal := räknaOrd("Hej hej på dig")

	// Det andra svaret säger om nyckeln finns.
	if n, finns := antal["hej"]; finns {
		fmt.Println("hej finns", n, "gånger")
	}

	// En map har ingen ordning. Sortera nycklarna om det spelar roll.
	var alla []string
	for ord := range antal {
		alla = append(alla, ord)
	}
	sort.Strings(alla)
	for _, ord := range alla {
		fmt.Println(" ", ord, antal[ord])
	}

	delete(antal, "hej")
	fmt.Println("kvar:", len(antal))

	// Prova: skriv ut orden med det vanligaste först.
}
