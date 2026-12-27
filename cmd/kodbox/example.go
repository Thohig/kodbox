package main

import (
	"errors"
	"fmt"
	"time"

	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/repo"
)

const exampleName = "hello-world"

// example är ett färdigt projekt som går att lägga in.
type example struct {
	about   string
	subject string // rubriken på den första commiten
	command string // det kör-knappen kör, tomt = ägaren får välja själv
	files   func(host string) map[string]string
}

var examples = map[string]example{
	exampleName: {"Exempelprojekt: samma hälsning i tre språk", "Hello, world!", "", exampleFiles},
	"go-grunder": {"Exempelprojekt: grunderna i Go, en lektion per fil", "Grunderna i Go",
		"go test ./... && go run .", goExampleFiles},
	"python-grunder": {"Exempelprojekt: grunderna i Python, en lektion per fil", "Grunderna i Python",
		"python3 -m unittest && python3 main.py", pythonExampleFiles},
}

// exampleFiles är exempelprojektets innehåll: samma hälsning i tre
// språk, och en README som visar hur man hämtar och skickar kod.
func exampleFiles(host string) map[string]string {
	if host == "" {
		host = "kodbox"
	}
	return map[string]string{
		"README.md": `# Hello, world!

Det här är ett exempelprojekt i Kodbox. Titta runt under Filer och
Historik, och prata om det i projektets kanal #hello-world.

## Hämta koden

    git clone ssh://` + host + `/hello-world
    cd hello-world
    go run hello.go

Du loggar in med samma SSH-nyckel som när du ringer upp.

## Skicka en ändring

Den som har skrivrätt i projektet kan skicka tillbaka kod:

    git commit -am "Min ändring"
    git push

Ägaren bestämmer under Medlemmar vilka som får läsa och skriva.

## Eget projekt

Tryck P i huvudmenyn och sedan N. Du får ett tomt arkiv och en egen
kanal, och bjuder själv in de medlemmar som ska vara med.
`,
		"hello.go": `package main

import (
	"fmt"
	"os"
)

// Kör med: go run hello.go [namn]
func main() {
	name := "världen"
	if len(os.Args) > 1 {
		name = os.Args[1]
	}
	fmt.Printf("Hej, %s!\n", name)
}
`,
		"hello.py": `#!/usr/bin/env python3
"""Kör med: python3 hello.py [namn]"""
import sys


def greet(name: str = "världen") -> str:
    return f"Hej, {name}!"


if __name__ == "__main__":
    print(greet(*sys.argv[1:2]))
`,
		"hello.sh": `#!/bin/sh
# Kör med: sh hello.sh [namn]
echo "Hej, ${1:-världen}!"
`,
	}
}

// cmdExample skapar ett exempelprojekt med en första commit. Kontot som
// anges blir ägare, och alla andra konton får läsrätt.
func cmdExample(cfg config.Config, app *core.Core, repos *repo.Store, args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return fmt.Errorf("skriv: kodbox example <ägare> [hello-world, go-grunder eller python-grunder], t.ex. kodbox example Stefan go-grunder")
	}
	name := exampleName
	if len(args) == 2 {
		name = args[1]
	}
	ex, ok := examples[name]
	if !ok {
		return fmt.Errorf("det finns inget exempelprojekt som heter %s. Välj hello-world, go-grunder eller python-grunder", name)
	}
	owner, err := app.AccountFromServer(args[0])
	if err != nil {
		return fmt.Errorf("hittar inget konto som heter %s", args[0])
	}
	p, err := app.CreateProject(owner.ID, name, ex.about)
	if err != nil {
		return err
	}
	if err := repos.Seed(p.ID, ex.files(cfg.Host), "Kodbox", ex.subject+"\n\nExempelprojektet som följer med Kodbox.\n", time.Now()); err != nil {
		return err
	}
	if _, err := app.RecordPush(owner.ID, p.ID, repo.DefaultBranch, 1, ex.subject); err != nil {
		return err
	}
	if ex.command != "" {
		if err := app.SetRunCommand(owner.ID, p.ID, ex.command); err != nil {
			return err
		}
	}
	names, err := app.AccountNamesFromServer()
	if err != nil {
		return err
	}
	readers := 0
	for _, name := range names {
		err := app.AddProjectMember(owner.ID, p.ID, name, core.ProjectRead)
		if errors.Is(err, core.ErrMemberLimit) {
			fmt.Println("Projektet är fullt. Resten av kontona lägger ägaren till själv.")
			break
		}
		if err == nil {
			readers++
		}
	}
	fmt.Printf("Projektet %s är skapat med %s som ägare. %d andra konton har läsrätt.\n", p.Name, owner.Name, readers)
	fmt.Println("De som är inne ser det nästa gång de öppnar Projekt.")
	return nil
}
