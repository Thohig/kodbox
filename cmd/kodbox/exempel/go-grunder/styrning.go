package main

import "fmt"

// betyg visar switch. Inget break behövs: bara ett fall körs.
func betyg(poäng int) string {
	switch {
	case poäng >= 90:
		return "A"
	case poäng >= 50:
		return "godkänt"
	default:
		return "underkänt"
	}
}

func visaStyrning() {
	// Inga parenteser runt villkoret, men alltid klamrar.
	if n := 7; n%2 == 0 {
		fmt.Println(n, "är jämnt")
	} else {
		fmt.Println(n, "är udda")
	}

	// for är den enda loopen, i några former.
	for i := 0; i < 3; i++ {
		fmt.Print(i, " ")
	}
	fmt.Println()

	n := 1
	for n < 100 { // som while i andra språk
		n *= 2
	}
	fmt.Println("första tvåpotensen över hundra är", n)

	// range går igenom en samling. I en sträng får man tecknen, och på
	// vilken byte varje tecken börjar.
	for plats, tecken := range "på" {
		fmt.Printf("byte %d: %c\n", plats, tecken)
	}

	// continue hoppar till nästa varv, break lämnar loopen.
	for i := 1; ; i++ {
		if i%2 == 0 {
			continue
		}
		if i > 5 {
			break
		}
		fmt.Print(i, " ")
	}
	fmt.Println()

	fmt.Println(betyg(95), betyg(60), betyg(10))

	// Prova: skriv FizzBuzz. Skriv talen 1 till 20, men Fizz om talet
	// går att dela med 3, Buzz om med 5, och FizzBuzz om med båda.
}
