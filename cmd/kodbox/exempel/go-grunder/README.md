# Grunderna i Go

En lektion per fil. Koden går att köra, och kommentarerna förklarar
vad den gör. Sist i varje fil finns något att prova själv.

| Fil | Handlar om |
|---|---|
| main.go | hur ett program börjar |
| variabler.go | variabler, konstanter, text och pekare |
| funktioner.go | flera svar, funktioner som värden, defer |
| styrning.go | if, for och switch |
| samlingar.go | slice och map |
| typer.go | struct, metoder och interface |
| fel.go | error, panic och recover |
| generiskt.go | funktioner och typer för flera sorters värden |
| samtidigt.go | goroutiner, kanaler och lås |
| funktioner_test.go | tester |

## I Kodbox

Med skrivrätt trycker du E på en fil för att öppna den i editorn:

- Ctrl+P kör testerna och sedan alla lektioner, med det du just skrev.
  Det sparas inte.
- Ctrl+N går till nästa fel.
- Ctrl+T visar funktionerna i filen, och Ctrl+D går till definitionen av
  namnet vid markören.
- Ctrl+Q visar alla tangenter.

Vill du ändra utan att röra de andras kod gör du ett eget projekt och
skickar dit en kopia.

## På din egen dator

    go run .
    go run . typer
    go test ./...
