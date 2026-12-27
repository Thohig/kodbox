package main

import "testing"

// Tester ligger i filer som slutar på _test.go, i funktioner som börjar
// på Test. Kör dem med: go test ./...
func TestAddera(t *testing.T) {
	if svar := addera(2, 3); svar != 5 {
		t.Errorf("addera(2, 3) = %d, väntade 5", svar)
	}
}

// Många fall i en tabell är det vanliga sättet i Go.
func TestSumma(t *testing.T) {
	fall := []struct {
		namn string
		tal  []int
		vill int
	}{
		{"inga tal", nil, 0},
		{"ett tal", []int{7}, 7},
		{"flera tal", []int{1, 2, 3}, 6},
		{"negativa", []int{-1, 1}, 0},
	}
	for _, f := range fall {
		t.Run(f.namn, func(t *testing.T) {
			if svar := summa(f.tal...); svar != f.vill {
				t.Errorf("summa(%v) = %d, väntade %d", f.tal, svar, f.vill)
			}
		})
	}
}

func TestLäsÅlder(t *testing.T) {
	if _, err := läsÅlder("tolv"); err == nil {
		t.Error("tolv borde ge ett fel")
	}
	if ålder, err := läsÅlder("30"); err != nil || ålder != 30 {
		t.Errorf("fick %d och %v", ålder, err)
	}
}
