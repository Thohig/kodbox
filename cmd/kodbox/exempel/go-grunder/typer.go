package main

import (
	"fmt"
	"math"
)

// En struct samlar värden som hör ihop. Namn med stor bokstav syns
// utanför paketet, namn med liten bokstav gör det inte.
type Cirkel struct {
	Radie float64
}

type Rektangel struct {
	Bredd, Höjd float64
}

// En metod är en funktion som hör till en typ.
func (c Cirkel) Yta() float64    { return math.Pi * c.Radie * c.Radie }
func (r Rektangel) Yta() float64 { return r.Bredd * r.Höjd }

// Med en pekare kan metoden ändra värdet. Utan får den en kopia.
func (r *Rektangel) Skala(gånger float64) {
	r.Bredd *= gånger
	r.Höjd *= gånger
}

// Ett interface säger vad något kan göra. Alla typer med metoden Yta är
// en Form. Man behöver inte skriva det någonstans.
type Form interface {
	Yta() float64
}

// String gör att fmt vet hur en Cirkel ska skrivas ut.
func (c Cirkel) String() string { return fmt.Sprintf("cirkel med radien %g", c.Radie) }

func störst(former []Form) Form {
	var bäst Form
	for _, f := range former {
		if bäst == nil || f.Yta() > bäst.Yta() {
			bäst = f
		}
	}
	return bäst
}

// Kub får allt som Rektangel har, genom att den ligger inuti.
type Kub struct {
	Rektangel
	Djup float64
}

func visaTyper() {
	r := Rektangel{Bredd: 2, Höjd: 3}
	r.Skala(2)
	fmt.Println("ytan efter skalning:", r.Yta())

	former := []Form{Cirkel{Radie: 1}, r}
	for _, f := range former {
		// En typ-switch tar reda på vad som finns i ett interface.
		switch v := f.(type) {
		case Cirkel:
			fmt.Println("en", v)
		case Rektangel:
			fmt.Printf("en rektangel, %g gånger %g\n", v.Bredd, v.Höjd)
		}
	}
	fmt.Printf("störst är %v\n", störst(former))

	k := Kub{Rektangel{2, 3}, 4}
	fmt.Println("kubens volym:", k.Yta()*k.Djup)

	// Prova: gör en Triangel med metoden Yta och lägg den i former.
}
