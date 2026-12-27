package main

import (
	"fmt"
	"strings"

	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/files"
)

// archiveExample är en exempelfil i filarkivet.
type archiveExample struct {
	area, name, description, content string
}

var archiveAreas = map[string]string{
	"texter":   "Läs det här först",
	"nostalgi": "Som det såg ut när modemet tjöt",
}

// ansi gör det lättare att skriva ANSI-färger i en vanlig sträng.
func ansi(s string) string { return strings.ReplaceAll(s, "^[", "\x1b[") }

// archiveExamples är filerna som "kodbox archive-example" lägger in.
// Allt är skrivet för Kodbox.
func archiveExamples(host string) []archiveExample {
	if host == "" {
		host = "kodbox"
	}
	return []archiveExample{
		{"texter", "LASMIG.TXT", "Välkommen till filarkivet: vad som finns här och hur man hämtar och skickar filer.", `VÄLKOMMEN TILL FILARKIVET
=========================

Här delar vi filer med varandra: små program, texter, byggen och
annat som inte hör hemma i ett Git-arkiv.

Hämta en fil
------------
Med samma SSH-nyckel som du ringer upp med:

    sftp ` + host + `
    sftp> ls
    sftp> get /texter/LASMIG.TXT

eller direkt:

    scp ` + host + `:/texter/LASMIG.TXT .

Skicka en fil
-------------
Sysop slår på uppladdning för ditt konto. Sedan:

    sftp> put minfil.zip /nostalgi/

Gå in i filarkivet efteråt, välj filen och tryck B för att skriva
en beskrivning. En fil utan beskrivning är en gåta.

Husregler
---------
1. Ladda bara upp sådant du har rätt att dela.
2. Beskriv det du laddar upp.
3. En fil skrivs inte över. Ta bort den gamla först.
4. Kontrollera gärna SHA-256-summan på det du hämtar.

Varje projekt har dessutom en egen area under /projekt/, som bara
projektets medlemmar ser.
`},
		{"texter", "SYSOP.TXT", "Ett brev från sysop om varför det finns ett filarkiv i en BBS år 2026.", `Från: Sysop
Till: Alla
Ärende: Varför ett filarkiv?

Hej!

En BBS utan filarea är som en kiosk utan godis. Man kan stå och
prata utanför, men något fattas.

Förr ringde man upp på natten, när samtalen var billigast, och lät
modemet arbeta medan man sov. På morgonen låg det en ny fil på
disketten, om ingen i huset hade lyft luren under tiden.

Här går det fortare. Men tanken är densamma: det du har gjort och
är stolt över kan någon annan ha glädje av. Lägg upp det, skriv ett
par rader om vad det är, och se vem som hämtar det.

Det finns ingen kvot. Du behöver inte ladda upp för att få ladda
ner. Men gör det gärna ändå.

/Sysop
`},
		{"texter", "TIOSAKER.TXT", "Tio saker vi saknar från BBS-tiden, och en vi inte saknar.", `TIO SAKER VI SAKNAR FRÅN BBS-TIDEN
==================================

10. Att veta precis vilka som var inne, eftersom det bara fanns
    en linje.
 9. Välkomstskärmar som någon hade ritat tecken för tecken.
 8. Filbeskrivningar på högst 45 tecken per rad.
 7. Att sysop kunde bryta in i ens session och säga hej.
 6. Spel där man fick trettio drag om dagen och sedan fick vänta.
 5. Tidsgränsen: fyrtiofem minuter, sedan var det någon annans tur.
 4. Att hämta en fil på 200 kB och hinna koka kaffe under tiden.
 3. Nummerlistor över andra BBS:er, alltid ett halvår för gamla.
 2. Känslan när uppringningen gick fram på första försöket.
 1. Ljudet.

Och en vi inte saknar: telefonräkningen.
`},
		{"nostalgi", "FILE_ID.DIZ", "Beskrivningsfilen så som den låg i varje arkiv: högst 45 tecken per rad.", `  ___________________________________________
 |                                           |
 |  K O D B O X   ·   F I L A R K I V E T    |
 |___________________________________________|
  Exempelfiler till Kodbox filarkiv.
  Texter, en färgskärm och ett litet
  program i BASIC. Fritt att sprida.
  Hämtas med sftp. Inget modem behövs.
 ---------------------------------------------
  [1/1]                          Kodbox  2026
`},
		{"nostalgi", "KODBOX.NFO", "Informationsfilen: logotyp i tecken och uppgifter om servern.", `
  ██╗  ██╗ ██████╗ ██████╗ ██████╗  ██████╗ ██╗  ██╗
  ██║ ██╔╝██╔═══██╗██╔══██╗██╔══██╗██╔═══██╗╚██╗██╔╝
  █████╔╝ ██║   ██║██║  ██║██████╔╝██║   ██║ ╚███╔╝
  ██╔═██╗ ██║   ██║██║  ██║██╔══██╗██║   ██║ ██╔██╗
  ██║  ██╗╚██████╔╝██████╔╝██████╔╝╚██████╔╝██╔╝ ██╗
  ╚═╝  ╚═╝ ╚═════╝ ╚═════╝ ╚═════╝  ╚═════╝ ╚═╝  ╚═╝

  ░▒▓█  En BBS över SSH, för att koda tillsammans  █▓▒░

  Adress ......: ssh ` + host + `
  Linjer ......: så många som ryms
  Hastighet ...: allt över 300 baud går bra
  Öppet .......: dygnet runt
  Inloggning ..: SSH-nyckel, inga lösenord
  Filer .......: sftp, samma adress

  Hälsningar till alla som fortfarande minns sitt
  gamla användarnamn.
`},
		{"nostalgi", "VALKOMMEN.ANS", "En välkomstskärm i färg. Hämta den och visa den med cat i en terminal.", ansi(`^[0m
^[1;36m   ▄█▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀█▄
^[1;36m   █ ^[1;33m░▒▓ ^[1;37mV Ä L K O M M E N   T I L L   K O D B O X ^[1;33m▓▒░ ^[1;36m█
^[1;36m   ▀█▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄█▀
^[0m
^[1;35m      CONNECT 14400^[0;37m   ·   ^[1;32mlinjen är klar^[0m

^[0;36m      [^[1;33mC^[0;36m]^[0;37m Chatt        ^[0;36m[^[1;33mP^[0;36m]^[0;37m Projekt
^[0;36m      [^[1;33mF^[0;36m]^[0;37m Filarkiv     ^[0;36m[^[1;33mL^[0;36m]^[0;37m Lägg på

^[1;30m      Tryck valfri tangent. Vilken som helst. Ja, den.^[0m
`)},
		{"nostalgi", "MODEMLJUD.TXT", "Uppringningen, nedskriven som den lät. Läses högt på egen risk.", `UPPRINGNING MED MODEM, NEDSKRIVEN EFTER MINNET
==============================================

  (lur av)        tuuuuuuuuuuuuuuuuuuuuut
  (slår numret)   bip bop bip bip bop bip bip
  (det ringer)    truuuut ...... truuuut ......
  (svar)          BIIIIIIIIIIIIIIIIIIIIIIIIIP
  (handskakning)  piiiii-äääääää-düüüüü
                  bing-bång-bing-bång
                  krrrrrrrrrschhhhhhhhhhhhh
                  schhhhhkkkkkrrrrrrrrr-piiii
                  düng. düng. düng.
                  schhhhhhhhhhhhhhhhhhhhhhhhh
  (tyst)

  CONNECT 14400

Den som hörde det här genom väggen klockan två på natten visste
att det skulle dröja innan telefonen blev ledig.
`},
		{"nostalgi", "HEJ.BAS", "Ett litet program i BASIC som frågar vad du heter och hälsar tio gånger.", `10 REM HEJ.BAS - ETT EXEMPEL TILL KODBOX FILARKIV
20 CLS
30 PRINT "VAD HETER DU";
40 INPUT N$
50 IF N$ = "" THEN N$ = "VÄRLDEN"
60 FOR I = 1 TO 10
70 PRINT TAB(I); "HEJ, "; N$; "!"
80 NEXT I
90 PRINT
100 PRINT "VÄLKOMMEN TILL KODBOX."
110 END
`},
	}
}

// cmdArchiveExample lägger exempelfilerna i filarkivet, i areorna
// texter och nostalgi. Kontot som anges står som uppladdare. Filer som
// redan finns rörs inte, så kommandot går att köra flera gånger.
func cmdArchiveExample(cfg config.Config, app *core.Core, store *files.Store, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("skriv: kodbox archive-example <uppladdare>, t.ex. kodbox archive-example Stefan")
	}
	owner, err := app.AccountFromServer(args[0])
	if err != nil {
		return fmt.Errorf("hittar inget konto som heter %s", args[0])
	}
	added := 0
	for _, ex := range archiveExamples(cfg.Host) {
		upload, err := store.Create(int64(len(ex.content)))
		if err != nil {
			return err
		}
		if _, err := upload.WriteAt([]byte(ex.content), 0); err != nil {
			upload.Abort()
			return err
		}
		blob, size, sum, err := upload.Commit()
		if err != nil {
			return err
		}
		ok, err := app.AddFileFromServer(owner.ID, ex.area, archiveAreas[ex.area], ex.name, ex.description, blob, size, sum)
		if !ok || err != nil {
			store.Delete(blob)
		}
		if err != nil {
			return err
		}
		if ok {
			added++
		}
	}
	if added == 0 {
		fmt.Println("Exempelfilerna finns redan i filarkivet.")
		return nil
	}
	fmt.Printf("%d exempelfiler ligger nu i areorna texter och nostalgi, med %s som uppladdare.\n", added, owner.Name)
	return nil
}
