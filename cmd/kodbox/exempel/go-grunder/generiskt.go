package main

import "fmt"

// Tal är alla typer som största kan jämföra. ~int betyder int och typer
// som bygger på int.
type Tal interface {
	~int | ~float64
}

// [T Tal] gör att funktionen fungerar för flera typer. Go räknar oftast
// ut själv vilken det är.
func största[T Tal](första T, resten ...T) T {
	bäst := första
	for _, t := range resten {
		if t > bäst {
			bäst = t
		}
	}
	return bäst
}

// filtrera behåller det som passar. any är vilken typ som helst.
func filtrera[T any](lista []T, passar func(T) bool) []T {
	var svar []T
	for _, v := range lista {
		if passar(v) {
			svar = append(svar, v)
		}
	}
	return svar
}

// Stapel är en egen samling som kan innehålla vad som helst.
type Stapel[T any] struct {
	delar []T
}

func (s *Stapel[T]) Lägg(v T) { s.delar = append(s.delar, v) }

func (s *Stapel[T]) Ta() (T, bool) {
	var v T
	if len(s.delar) == 0 {
		return v, false
	}
	v = s.delar[len(s.delar)-1]
	s.delar = s.delar[:len(s.delar)-1]
	return v, true
}

func visaGeneriskt() {
	fmt.Println(största(3, 9, 4), största(1.5, 0.5))

	jämna := filtrera([]int{1, 2, 3, 4}, func(n int) bool { return n%2 == 0 })
	fmt.Println("jämna:", jämna)

	var s Stapel[string]
	s.Lägg("underst")
	s.Lägg("överst")
	v, _ := s.Ta()
	fmt.Println("tog", v)

	// Prova: skriv gör[T, U any](lista []T, f func(T) U) []U, som gör
	// om varje del i en lista.
}
