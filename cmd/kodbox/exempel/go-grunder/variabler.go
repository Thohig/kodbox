package main

import "fmt"

// En konstant kan inte ändras. iota räknar upp från noll.
const pi = 3.14159

const (
	måndag = iota // 0
	tisdag        // 1
	onsdag        // 2
)

func visaVariabler() {
	// var med typ, eller := som räknar ut typen själv.
	var ålder int = 42
	namn := "Ada"

	// En variabel utan värde får typens nollvärde, aldrig skräp.
	var antal int   // 0
	var text string // ""
	var klar bool   // false
	fmt.Println(namn, ålder, antal, text == "", klar)

	// Go gör inte om tal åt dig. Det skriver man ut.
	radie := 2
	yta := pi * float64(radie*radie)
	fmt.Printf("ytan är %.2f\n", yta)

	// En sträng är byte i UTF-8. Räkna tecken med []rune.
	ord := "åäö"
	fmt.Println(len(ord), "byte,", len([]rune(ord)), "tecken")

	fmt.Println("onsdag är dag", onsdag, "och måndag är dag", måndag)

	// En pekare är adressen till ett värde. & tar adressen, * följer den.
	p := &ålder
	*p = 43
	fmt.Println("nu är åldern", ålder)

	// Prova: ta bort raden med yta ovan. Go vägrar kompilera kod med
	// variabler som inte används.
}
