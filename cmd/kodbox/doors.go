package main

import "kodbox/internal/door"

// doors är programmen som går att starta inifrån Kodbox på den här
// servern. Listan är tom än så länge, och då syns inget i menyn.
//
// En ny door läggs till här:
//
//	r.Add(door.Door{Key: "fragesport", Title: "Frågesport", Program: quiz.New(db)})
//
// Programmet kan vara Go-kod i samma process eller något som ansluter
// till en container. Se paketet door för vad som gäller.
func doors() *door.Registry {
	r := door.NewRegistry()
	return r
}
