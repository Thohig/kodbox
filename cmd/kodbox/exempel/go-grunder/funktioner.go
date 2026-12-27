package main

import (
	"fmt"
	"strings"
)

// Typen står efter namnet. Har flera parametrar samma typ räcker det
// att skriva den en gång.
func addera(a, b int) int {
	return a + b
}

// En funktion kan ge flera svar.
func dela(a, b int) (kvot, rest int) {
	return a / b, a % b
}

// ... tar emot hur många värden som helst, som en slice.
func summa(tal ...int) int {
	totalt := 0
	for _, t := range tal {
		totalt += t
	}
	return totalt
}

// En funktion är också ett värde, och kan ges till en annan funktion.
func ändra(ord []string, hur func(string) string) []string {
	var svar []string
	for _, o := range ord {
		svar = append(svar, hur(o))
	}
	return svar
}

// räknare ger en funktion som minns sin egen variabel.
func räknare() func() int {
	n := 0
	return func() int {
		n++
		return n
	}
}

func visaFunktioner() {
	fmt.Println("2 + 3 =", addera(2, 3))

	kvot, rest := dela(17, 5)
	fmt.Println("17 / 5 =", kvot, "rest", rest)

	// _ slänger ett svar man inte behöver.
	_, rest = dela(10, 4)
	fmt.Println("resten av 10 / 4 är", rest)

	fmt.Println("summan är", summa(1, 2, 3, 4))
	fmt.Println(ändra([]string{"hej", "go"}, strings.ToUpper))

	nästa := räknare()
	nästa()
	fmt.Println("räknaren står på", nästa())

	// defer körs när funktionen är klar, hur den än slutar. Det används
	// för att städa, till exempel stänga en fil.
	defer fmt.Println("detta skrivs sist")
	fmt.Println("detta skrivs först")

	// Prova: skriv en funktion medel(tal ...int) float64, och ett test
	// för den i funktioner_test.go.
}
