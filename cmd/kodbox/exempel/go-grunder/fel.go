package main

import (
	"errors"
	"fmt"
	"strconv"
)

// Fel är vanliga värden. En funktion som kan misslyckas ger ett error
// sist, och nil betyder att det gick bra.
var ErrFörUng = errors.New("för ung")

func läsÅlder(text string) (int, error) {
	ålder, err := strconv.Atoi(text)
	if err != nil {
		// %w lägger till en förklaring och behåller det ursprungliga felet.
		return 0, fmt.Errorf("åldern %q är inget tal: %w", text, err)
	}
	if ålder < 18 {
		return ålder, ErrFörUng
	}
	return ålder, nil
}

// säkert visar panic och recover. Panic är för sådant som aldrig ska
// hända, till exempel ett index utanför en slice. Använd error för
// resten.
func säkert(gör func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("räddade: %v", r)
		}
	}()
	gör()
	return nil
}

func visaFel() {
	for _, text := range []string{"30", "12", "tolv"} {
		ålder, err := läsÅlder(text)
		switch {
		case errors.Is(err, ErrFörUng):
			fmt.Println(ålder, "är för ung")
		case err != nil:
			fmt.Println("fel:", err)
		default:
			fmt.Println(ålder, "går bra")
		}
	}

	tal := []int{1, 2, 3}
	plats := 10
	fmt.Println(säkert(func() { fmt.Println(tal[plats]) }))

	// Prova: ge ett eget fel för negativa åldrar.
}
