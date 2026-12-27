// Grunderna i Go, en lektion per fil. Börja här och läs sedan filerna
// i samma ordning som i listan nedanför.
package main

import (
	"fmt"
	"os"
)

// lektion är ett namn och en funktion som visar något.
type lektion struct {
	namn string
	kör  func()
}

var lektioner = []lektion{
	{"variabler", visaVariabler},
	{"funktioner", visaFunktioner},
	{"styrning", visaStyrning},
	{"samlingar", visaSamlingar},
	{"typer", visaTyper},
	{"fel", visaFel},
	{"generiskt", visaGeneriskt},
	{"samtidigt", visaSamtidigt},
}

// Programmet börjar alltid i main.
//
//	go run .            kör alla lektioner
//	go run . typer      kör en lektion
func main() {
	valda := os.Args[1:]
	hittade := 0
	for _, l := range lektioner {
		if len(valda) > 0 && valda[0] != l.namn {
			continue
		}
		hittade++
		fmt.Printf("== %s ==\n", l.namn)
		l.kör()
		fmt.Println()
	}
	if hittade == 0 {
		fmt.Println("Det finns ingen lektion som heter", valda[0])
		os.Exit(1)
	}
}
