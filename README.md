# Kodbox

En BBS över SSH. Man skriver `ssh kodbox` och hamnar direkt i ett
terminalprogram med chatt i realtid. Det finns inget skal bakom.

Allt är en enda binär skriven i Go, med SQLite som databas.

## Kom igång lokalt

Du behöver Go 1.27 eller senare.

```bash
go build -o kodbox ./cmd/kodbox
```

Skapa det första sysop-kontot med din publika SSH-nyckel:

```bash
./kodbox sysop Stefan ~/.ssh/id_ed25519.pub
```

Starta servern. Den lyssnar på `127.0.0.1:2222` och lägger databasen och
värdnyckeln i mappen `data/`, som skapas vid första starten.

```bash
./kodbox serve
```

Ring upp från ett annat fönster:

```bash
ssh -p 2222 localhost
```

Vill du kunna skriva bara `ssh kodbox` lägger du det här i `~/.ssh/config`:

```
Host kodbox
    HostName localhost
    Port 2222
```

## Bjud in någon

1. Ring upp som sysop, välj **S** (Sysop) och sedan **I** (Skapa inbjudningskod).
   Koden visas en gång. Den gäller en gång, i sju dagar.
2. Skicka koden och adressen till den du bjuder in.
3. Den inbjudna ringer upp med sin egen SSH-nyckel, skriver koden och väljer
   ett namn. Sedan är kontot klart och knutet till den nyckeln.

Du kan också skapa en kod direkt på servern:

```bash
./kodbox invite
```

## Bra att veta om nycklar

- Kontot avgörs av nyckeln, aldrig av användarnamnet. `ssh vadsomhelst@kodbox`
  ger samma konto.
- En okänd nyckel kommer bara till kodskärmen.
- **Fler enheter:** välj **N** (Mina nycklar) och sedan **N** igen för att få en
  nyckelkod. Ring upp från den nya enheten och skriv koden på kodskärmen, så
  läggs den enhetens nyckel till på ditt konto.
- **Har du flera nycklar på samma dator** erbjuder `ssh` dem i tur och ordning,
  och Kodbox tar den första. Hamnar du på kodskärmen fast du har ett konto har
  fel nyckel kommit först. Peka ut rätt nyckel i `~/.ssh/config`:

  ```
  Host kodbox
      IdentityFile ~/.ssh/id_ed25519
      IdentitiesOnly yes
  ```

## I programmet

| Tangent | Var | Vad |
|---|---|---|
| **C** | Huvudmenyn | Chatt |
| **A** | Huvudmenyn | Anslagstavlan |
| **P** | Huvudmenyn | Projekt (om funktionen är påslagen för kontot) |
| **O** | Huvudmenyn | Ormtornet (om spelet är påslaget på servern) |
| **V** | Huvudmenyn | Vilka som är inne just nu, och vad de gör. **P** slår på pling |
| **N** | Huvudmenyn | Mina nycklar |
| **I** | Huvudmenyn | Info: servern och det senaste i Kodbox |
| **S** | Huvudmenyn | Sysop-menyn (bara sysop) |
| **L** | Huvudmenyn | Lägg på |
| Tab | Chatten | Byt kanal |
| PgUp/PgDn, ↑↓ | Chatten | Bläddra i historiken. Listen till höger visar var du är (inte i en smal terminal) |
| Ctrl+T eller `/skriv` | Chatten | Dölj eller visa ditt skrivande för andra |
| `/borta` eller `/borta lunch` | Chatten | Visa dig som borta, med eller utan orsak, tills nästa tangent |
| `/tärning`, `/tärning 2t6+3` | Chatten | Slå tärning |
| `/slant` | Chatten | Singla slant |
| `/räkna 1250 * 1,25` | Chatten | Räkna ut något |
| `/python 2**64` | Chatten | Kör en rad Python (om *Köra kod* är påslaget för kontot) |
| `/film [' ' * x + '>o)' for x in range(30)]` | Chatten | Spela upp bilder som Python ritar (kräver också *Köra kod*) |
| `/` | Chatten | Visa en ruta med de kommandon som passar det du skriver |
| `/torn`, `/norr`, `/ta`, `/karta` | Chatten | Vandra ihop i Ormtornet (om *Ormtornet* är påslaget för kontot) |
| `/fråga Mat? pizza, sushi` | Chatten | Starta en omröstning |
| `/rösta 1`, `/klar` | Chatten | Rösta, och avsluta sin omröstning |
| `/jag dansar`, `/kram Cia` | Chatten | Visa vad du gör: `* Bo dansar` |
| `/kanaler` | Chatten | Välj bland alla kanaler, även de dolda |
| `/hjälp` | Chatten | Alla kommandon |
| `/radera` | Chatten | Välj en rad att ta bort (bara sysop) |
| Esc | Överallt | Tillbaka |
| Ctrl+C | Överallt | Lägg på |

**Levande skrivande.** I chatten ser de andra i kanalen vad du skriver medan
du skriver, på en rad under historiken: `Bo skriver: har du provat att byg▌`.
När du trycker Enter blir det en vanlig rad. Utkast sparas aldrig, så det du
suddar finns ingenstans efteråt, men det har hunnit synas. Vill du inte det
trycker du Ctrl+T eller skriver `/skriv`. Valet sparas på kontot.

**Vilka som är inne och vad som är nytt.** Till höger i chatten står vilka som
är inne just nu, och sist de som är borta, med orsaken om de har sagt någon. I
en terminal smalare än 80 tecken står namnen på en rad överst i stället. Utanför chatten visar sidhuvudet hur många chattrader från
andra du inte har läst. Den som inte har tryckt på en tangent på tio minuter
(`away_minutes` i konfigen) visas som borta, och den som är inne från flera
enheter först när alla är stilla. `/borta` gör det direkt. Första tangenten
tar en tillbaka, och chatten säger då hur många rader som kom under tiden.

**Tärning, slant och omröstningar.** Servern slår tärningen och singlar
slanten, så raden börjar med `[tärning]` eller `[slant]`. En sådan rad går
inte att skriva själv: det man skriver efter `/jag` börjar alltid med en
stjärna. I en omröstning har varje konto en röst, som går att ändra. Bara
antalet röster visas, inte vem som röstade på vad. Det kan pågå en omröstning
i varje kanal, och efter ett dygn går det inte längre att rösta. Utan svar
efter frågan blir det ja och nej, och `/fråga Pizza eller sushi?` fungerar
också.

**Räkna i chatten.** `/räkna` fungerar för alla och körs i Kodbox självt.
Det förstår `+ - * / ^ mod !`, parenteser, procent (`200 + 25%`,
`25% av 200`), `pi`, `e`, `sqrt`, `abs`, `avrunda`, `ln`, `log` (bas tio) och
`sin`, `cos` och `tan` i grader. Komma och punkt är båda decimaltecken. Svaret
står efter `=` när det är exakt och efter `≈` när det är avrundat.

**Python i chatten.** `/python sum(range(101))` kör raden i en tom
engångscontainer och visar koden och svaret i kanalen. Är det sista ett
uttryck skrivs värdet ut, annars används `print`. Flera satser skiljs åt med
semikolon: `/python import datetime; datetime.date.today()`. Containern har
inget nät och ingen kod från något projekt, och försvinner efteråt, så inget
finns kvar till nästa rad. Den avbryts efter tio sekunder. Av en lång
utskrift visas de tolv sista raderna. Var och en kan köra en i taget, och
containern räknas mot serverns gräns.

**Film i chatten.** `/film` kör en rad Python på samma sätt och med samma
gränser, men spelar upp bilderna på samma plats i chatten, fem i sekunden.
Är det sista en lista blir varje värde en bild. Annars tar `bild()` det som
har skrivits ut sedan förra bilden, och `bild(text)` visar texten. En film
är högst 60 bilder på 12 rader och 100 tecken, och koden stoppas när den
sextionde är ritad. Bara de som är inne i kanalen ser filmen. Den sista
bilden är den som sparas i historiken.

**Tysta projektkanaler** döljs i kanalraden när ingen har skrivit och inget
har körts där på ett dygn. De kommer tillbaka så fort något händer, och en
kanal med olästa rader döljs aldrig. `/kanaler` visar alla, och **K** i ett
projekt öppnar dess kanal som vanligt.

**Anslagstavlan.** Under **A** finns lappar som alla ser och kan svara på.
Den med senaste svaret ligger överst. Var och en ändrar och tar bort sitt
eget. Sysop kan ta bort allas, vilket loggas, och fästa högst tre lappar
överst. En ny lapp ger en rad i den första kanalen i chatten, men ett svar gör
det inte. Efter 90 dagar utan svar flyttas lappen till de gamla (**G**), där
den går att läsa, söka fram (**/**) och svara på. Inget raderas av sig självt.
Sysop kan stänga av *Skriva på anslagstavlan* för ett konto; läsa kan alla.

**Pling.** Med **P** under **V** ger terminalen en signal när någon annan
ringer upp. Det är avstängt från början, och valet sparas på kontot. Om det
hörs eller bara blinkar bestämmer terminalen. Det plingar inte för en enhet
till, för den som är tillbaka inom en minut eller efter en omstart av Kodbox.

Sysop kan skapa inbjudningskoder och kanaler, stänga av och öppna konton och
läsa loggen över vad sysopar har gjort. Att stänga av ett konto bryter dess
pågående sessioner direkt.

**Huvudmenyn** har rutor i en bred terminal. Överst står de senaste
raderna i chatten, från alla kanaler du ser, med en prick framför dem du
inte har läst och en rad om vilka som skriver just nu. Rutan är bara till
för att läsa: tryck **C** för att svara, och det är först i chatten som
raderna räknas som lästa. Programkörningar visas inte i rutan, bara i
projektets kanal och under Provkör. Under den står servern (operativsystem,
processor, minne och ledigt på disken) och de senast tillagda funktionerna,
därunder vädret, om det är påslaget på servern, och sist de senaste lapparna
på anslagstavlan. Får den rutan inte plats i en låg eller smal terminal står
lappar med något nytt under "Sedan sist".

Under hälsningen står vad de andra som är inne gör, till exempel "Cia
chattar · Bo i Ormtornet". Alla ser det, även i en smal terminal. Där står
bara vilken del av Kodbox det är, aldrig vilket projekt, vilken kanal, fil
eller vilket brev. Texterna finns i `internal/ui/doing.go`.

I en smal terminal står chatten som rader under "Sedan sist", och
uppgifterna om servern finns under **I**. Listan över nyheter
står i `internal/ui/info.go`; lägg till en rad där när något nytt är klart.

## Projekt

Ett projekt är ett Git-arkiv med medlemmar och en egen kanal. Tryck **P** i
huvudmenyn och **N** för att skapa ett. Namnet får innehålla a–z, siffror,
`-` och `_`.

- **Bara medlemmarna ser projektet**, dess kod och dess kanal. Sysop ser att
  det finns och kan ta bort det, men kan inte läsa det.
- **Roller:** ägaren bestämmer allt, *skriva* får hämta och skicka kod,
  *läsa* får bara hämta. Ägaren lägger till medlemmar under **M**.
- **I programmet** bläddrar du i filer (**F**) med färgad syntax och i
  historiken (**H**) med ändringarna i varje commit.
- **Sedan sist** på huvudmenyn visar nya pushar i dina projekt.

Kod hämtas och skickas med vanlig git, med samma SSH-nyckel som du ringer
upp med:

```sh
git clone ssh://kodbox.example.org/hello-world
git push
```

Kör servern på en annan port än 22 anger du den i adressen:
`ssh://localhost:2222/hello-world`. Sätt `host` i konfigen så visar Kodbox
rätt adress i projektet.

Det här är det ena av två undantag från "ingen exec"; det andra är sftp
mot filarkivet, se nedan. SSH-servern släpper igenom
`git-upload-pack` och `git-receive-pack` med ett projektnamn, och inget
annat. Inte heller de körs som klienten skrev dem: Kodbox slår upp
projektet, kontrollerar i `core` att nyckelns konto får det den ber om och
startar git själv med arkivets sökväg. Dessutom gäller:

- Historia skrivs inte över och grenar tas inte bort (tvingad push nekas).
- Program i arkivet (hooks) körs aldrig.
- En push får vara högst `project_max_mb`, och ett projekt som nått den
  storleken tar inte emot mer.
- Högst två hämtningar eller pushar åt gången per konto.

`git` måste vara installerat på servern (`apt install git`).

**Exempelprojekt.** `kodbox example <ägare>` skapar projektet `hello-world`
med en första commit. Kontot du anger blir ägare och alla andra konton får
läsrätt. `kodbox example <ägare> go-grunder` skapar i stället ett projekt
som visar grunderna i Go, en lektion per fil, med tester och färdigt
kör-kommando. `python-grunder` är detsamma för Python.

## Funktioner per medlem

Sysop väljer vilka funktioner varje konto har: **S**, **K**, välj kontot och
tryck **F**.

| Funktion | Standard | |
|---|---|---|
| Projekt | på | |
| GitHub | av | kräver `[github]` i konfigen |
| E-post | av | kräver `[mail]` i konfigen |
| Doors | på | syns bara om servern har några |
| Köra kod | av | kräver `[containers]` i konfigen |
| Ladda upp filer | av | kräver `[files]` i konfigen; att hämta får alla |
| Ormtornet | på | kräver `[ormtornet]` i konfigen |

Ändringen gäller direkt, även för den som är inne, och den kontrolleras i
`core` vid varje åtgärd och inte bara i menyn. Chatten är alltid på.

## Kommandon

```
kodbox [-config fil] <kommando>

serve                       starta servern, allt i ett program
gateway                     starta bara växeln som håller SSH-linjerna
backend                     starta Kodbox bakom växeln
sysop <namn> <nyckelfil>    skapa ett sysop-konto med en publik SSH-nyckel
invite                      skapa en inbjudningskod
example <ägare> [projekt]   skapa hello-world, go-grunder eller python-grunder
archive-example <konto>     lägg exempelfiler i filarkivet
migrate                     kör databasmigreringar och visa version
backup [mapp eller fil]     skriv en kopia av databasen, projektens kod och filarkivet
```

## Konfiguration

Utan konfigfil gäller standardvärdena. Vill du ändra något:

```bash
cp kodbox.example.toml kodbox.toml
```

I filen ställer du in adress, datamapp och alla gränser: anslutningar per
IP-adress, oregistrerade anslutningar, kodförsök, sessioner per konto och
chattrader per tidsenhet, och för projekt: antal per konto, medlemmar,
storlek och längsta tid för en hämtning. Kommentarerna i filen förklarar varje rad.

`kodbox.toml`, `data/` (databas och värdnyckel) och `backup/` ligger i
`.gitignore` och ska aldrig checkas in.

## GitHub (valfritt)

Kopplingen är avstängd som standard och valfri på tre nivåer:

1. **Servern:** sätt `enabled = true` under `[github]` i `kodbox.toml`
   och starta om `kodbox-backend`.
2. **Medlemmen:** sysop slår på GitHub för kontot (S, K, välj konto,
   F). Medlemmen lägger sedan in sin egen token under **G** i ett
   projekt.
3. **Projektet:** ägaren väljer vilket arkiv projektet hör till.

Sedan går det att hämta från och skicka till GitHub, läsa och skapa
pull requests och ärenden och kommentera, allt med den egna token.

- **Token:** en finkornig personlig token som bara gäller de arkiv som
  ska användas, med läs- och skrivrätt för Contents. Pull requests och
  ärenden kräver motsvarande rättigheter. Den klistras in i Kodbox,
  aldrig någon annanstans, och visas inte igen.
- **Lagring:** krypterad i databasen med nyckelfilen `secret.key` i
  datamappen. Nyckelfilen följer inte med i `kodbox backup`. Spara den
  för sig: utan den får medlemmarna lägga in sina tokens igen. Den som
  har root på servern kan komma åt både databasen och nyckelfilen.
- **Hämta** skapar grenar som saknas och flyttar fram grenar som bara
  ligger efter. **Skicka** tvingar aldrig. Har en gren ändrats på båda
  håll rörs den inte: slå ihop med git på din dator.
- **Bevaka:** ägaren kan slå på bevakning med **B**. Då frågar servern
  GitHub var femte minut, hämtar som **Hämta** gör och skriver nya
  commits i projektets kanal, en rad per gren med rubrikerna under. Det
  görs med ägarens token, och inget behöver öppnas mot servern utifrån.
  Det som skickas från Kodbox räknas inte som nytt, och det som redan
  fanns när bevakningen slogs på skrivs inte. Har en gren gått isär
  visas det nya ändå, men grenen här rörs inte. Slutar det fungera, till
  exempel för att token gått ut, sägs det en gång i kanalen och står
  under **G**. Då frågar servern allt mer sällan, som minst en gång i
  timmen, tills ägaren lägger in en ny token. Byts arkivet slås
  bevakningen av.
- **Storlek:** Kodbox kan inte veta hur stort ett arkiv är innan det
  hämtas. Blir projektet större än `project_max_mb` sägs det efteråt.
- Commits från editorn får adressen GitHub känner igen för den som har
  lagt in en token, så att de räknas som medlemmens där.

## Editorn

E på en fil i ett projekt öppnar den gemensamma editorn. Alla som har
filen öppen ser samma text och varandras markörer.

| Tangent | Gör |
|---|---|
| Ctrl+S | Spara som en commit |
| Ctrl+Z, Ctrl+Y | Ångra, gör om |
| Ctrl+F | Sök. Enter eller ↓ nästa, ↑ förra, Tab ersätt, Ctrl+A i alla filer |
| F3, Shift+F3 | Nästa och förra träffen, utan sökrutan |
| Ctrl+G | Gå till rad: `12`, eller `12:5` för rad och kolumn |
| Tab | Fyll i ordet man skriver, annars ett steg indrag |
| Ctrl+mellanslag | Fyll i ordet |
| Shift+Tab | Dra ut raden ett steg |
| Ctrl+T | Funktionerna i filen |
| Ctrl+D | Gå till definitionen av namnet vid markören |
| Ctrl+B | Tillbaka dit man var |
| Ctrl+P | Provkör med det osparade |
| Ctrl+O | Hela utskriften från provkörningen |
| Ctrl+U (även Ctrl+/) | Kommentera raden eller ta bort kommentaren, och gå till nästa |
| Ctrl+L | Formatera Go som gofmt |
| Ctrl+N (även F8) | Nästa syntaxfel i Go och Python, eller nästa fel i utskriften |
| Ctrl+Q (även F1) | Visa alla tangenter |
| Alt+↑, Alt+↓ | Flytta raden |
| Ctrl+K | Ta bort raden |
| Ctrl+R | Släng allas osparade ändringar |

- **Ångra gäller bara det egna.** Det andra har skrivit står kvar, även
  mitt i det man ångrar. Det går inte att ångra längre tillbaka än till
  när man öppnade filen, och inte förbi Ctrl+R eller en omstart av
  Kodbox.
- **Sök** skiljer på stora och små bokstäver bara om man skriver någon
  stor. Ctrl+A i ersättningen byter alla på en gång, högst 1000 rader åt
  gången, och ångras med ett tryck.
- **Indrag** följer filen: tabbar eller så många mellanslag som den
  redan har, annars det som är vanligt för filtypen. Enter efter `{`,
  `(` eller `[`, och efter `:` i Python och YAML, går in ett steg.
- **Kodkontroll för Go.** När ingen har skrivit på en knapp sekund
  kontrolleras syntaxen. Raden med fel får rött nummer och felet står
  längst ner, med Gos egna ord. Bara syntaxen kontrolleras: fel typer,
  oanvända variabler och namn som inte finns syns först när man kör
  koden. Kontrollen körs i Kodbox och kör inget av koden.
- **Kodkontroll för Python** görs i två steg. Medan man skriver letar
  Kodbox själv efter det vanligaste: parenteser och citattecken som inte
  stängs, fel indrag, glömda kolon och `=` i stället för `==`. Den visar
  ett fel i taget och missar en del. När den inte hittar något frågar
  Ctrl+N riktiga Python i en engångscontainer, som tolkar filen utan att
  köra den. Det kräver funktionen Köra kod; utan den får man bara det
  första steget.
- **Provkör utkastet.** Ctrl+P kör projektets kommando på grenens senaste
  commit, med allt osparat på grenen ovanpå, även det andra håller på
  med. Rubriken säger hur många osparade filer som kom med. Resultatet
  visas under koden, bara för den som körde. Inget sparas och inget
  hamnar i kanalen. Samma behörighet och gränser som för Provkör gäller,
  med en körning i taget per medlem och projekt. Esc avbryter.
- **Hopp från fel.** Platser som `main.go:12` i utskriften blir mål för
  Ctrl+N, även i andra filer.
- **Fylla i ord** bygger på ord i filen, i andra filer av samma slag och
  i språket (Go och Python). Finns det flera väljer man med Tab och
  Enter, och Esc stänger förslagen.
- **Definitioner** hittas på namnet, inte på full förståelse av koden.
  Finns namnet på flera ställen får man välja.
- **Sök i alla filer** letar även i det osparade. Den som bara har
  läsrätt söker med S under Filer, och ser då inte de andras utkast.
  Binära filer och filer över 512 kB hoppas över, och högst 8 MB per
  projekt söks igenom.
- **Ändringarna innan man sparar** visas med Ctrl+D i spara-rutan.
- **Formatering** görs bara när man trycker Ctrl+L, inte av sig själv
  när man sparar, och ångras med ett tryck. Filer över 300 kB varken
  kontrolleras eller formateras.
- **Parentesen som hör ihop** med den vid markören stryks under, om den
  syns på skärmen.

## E-post (valfritt)

En e-postklient mot medlemmens egen brevlåda, över IMAP och SMTP.
Avstängd som standard och valfri på tre nivåer:

1. **Servern:** sätt `enabled = true` under `[mail]` i `kodbox.toml`
   och starta om `kodbox-backend`.
2. **Medlemmen:** sysop slår på E-post för kontot (S, K, välj konto,
   F). Funktionen är av för alla tills dess.
3. **Brevlådan:** medlemmen trycker E i huvudmenyn och K, och skriver
   in sin adress och ett **applösenord**. Använd aldrig det vanliga
   lösenordet.

Sedan går det att läsa, söka, flagga, arkivera, slänga, svara och
skriva nya brev.

- **Inga brev lagras i Kodbox.** De hämtas från medlemmens e-postserver
  när de läses. Det enda som sparas är var brevlådan finns och
  applösenordet, krypterat med `secret.key` som andra hemligheter.
- **Applösenordet är känsligt.** Den som har root på servern kan i
  princip komma åt det, och med tillgång till någons e-post går det att
  återställa lösenord på andra tjänster. Det står på skärmen när man
  kopplar brevlådan. X kopplar loss den och tar bort lösenordet.
- **Bara krypterat och bara e-post.** IMAP på port 993 och SMTP på 465
  eller 587 med STARTTLS. Kodbox ansluter inte till andra portar och
  inte till adresser på det egna nätet.
- **HTML-brev visas som text.** Bilder och annat hämtas aldrig, och
  länkar visas med sin adress. Bilagor visas bara med namn och storlek.
- **Kända leverantörer** fylls i av sig själva: Gmail, iCloud, Fastmail
  och Yahoo (kontrollerat mot deras hjälpsidor 2026-12-27). För andra
  skriver man in servrarna själv. Outlook.com, Hotmail och Proton går
  inte: de kräver inloggning via webbläsare eller ett eget program.
- **Skickade brev** sparas av e-postservern om den gör det själv, som
  Gmail. Kodbox lägger ingen egen kopia i Skickat.

## Köra kod i containrar (valfritt)

En medlem kan öppna en terminal i en isolerad container med en kopia
av ett projekts kod: R i projektet. Avstängt som standard och valfritt
på två nivåer: `[containers] enabled = true` i `kodbox.toml`, och
sysop slår på **Köra kod** för kontot (S, K, välj konto, F).

- **En container per medlem och projekt.** Koden kopieras in från
  huvudgrenen när containern skapas. Inget förs tillbaka till
  projektet: det som ska sparas får man pusha eller skriva i editorn.
- **Isolering:** Podman utan root, inget nät, skrivskyddat system,
  inga extra rättigheter. Bara `/work` och `/tmp` går att skriva i, och
  de ligger i minnet.
- **Gränser** (standardvärden, ändras under `[containers]`): 512 MB
  minne där filerna i `/work` räknas in, 128 MB i `/work`, en kärna,
  128 processer, 2 timmars livstid, 2 containrar per konto och 4 på
  servern.
- **Lever utanför Kodbox.** Containern finns kvar när man går ut ur
  den, lägger på eller när Kodbox uppdateras. R går in igen, X stoppar
  och tar bort den. Skalet man satt i överlever inte, bara filerna och
  det som kör i bakgrunden.
- **Isoleringen är Linuxkärnans.** Den räcker för medlemmar man
  känner, inte för kod från vem som helst.
- **Avstängt konto:** sessionen bryts direkt, även i containern. Själva
  containern ligger kvar tills tiden är slut.

### Provkör

P i ett projekt öppnar kör-knappen. K kör projektets kommando, till
exempel `go test ./...`, på huvudgrenens senaste commit i en ny
container som tas bort efteråt. Resultatet läggs som en rad i
projektets kanal, med slutet av utskriften, så att alla medlemmar ser
det. Hela utskriften (de sista 64 kB) finns under Provkör.

- **Kommandot** sätts av projektets ägare med C, och lagras i Kodbox,
  inte i arkivet. Den som bara har skrivrätt kan alltså inte ändra vad
  knappen gör för de andra.
- **Vem får köra:** den som har funktionen Köra kod och skrivrätt i
  projektet. Med läsrätt ser man körningarna.
- **Gränser:** samma isolering som ovan, högst en minut, en körning i
  taget per projekt, och körningen räknas mot serverns tak för
  containrar.
- **Inget körs av sig självt.** En push eller ett sparande i editorn
  startar ingen körning.

### Sätta upp det på servern

Containrarna körs av en egen användare, `kodbox-run`, och Kodbox når
dess Podman genom en socket. Den som tar sig ut ur en container hamnar
då hos `kodbox-run`, som inte kan läsa Kodbox databas eller nyckelfil,
och Kodbox-tjänsten behåller alla sina skydd.

```bash
apt install podman passt uidmap slirp4netns dbus-user-session
useradd --system --create-home --home-dir /var/lib/kodbox-run --shell /usr/sbin/nologin kodbox-run
usermod --add-subuids 200000-265535 --add-subgids 200000-265535 kodbox-run
usermod -aG kodbox-run kodbox
echo "d /run/kodbox-run 0750 kodbox-run kodbox-run -" > /etc/tmpfiles.d/kodbox-run.conf
systemd-tmpfiles --create
loginctl enable-linger kodbox-run
```

Lägg sedan det här i
`/var/lib/kodbox-run/.config/systemd/user/podman.socket.d/override.conf`
(ägd av `kodbox-run`), så att socketen hamnar där Kodbox når den:

```ini
[Socket]
ListenStream=
ListenStream=/run/kodbox-run/podman.sock
SocketMode=0660
```

```bash
systemctl --user -M kodbox-run@ enable --now podman.socket
systemd-run --user -M kodbox-run@ --wait --pipe podman pull docker.io/library/debian:trixie
```

I `kodbox.toml`:

```toml
[containers]
enabled = true
image   = "docker.io/library/debian:trixie"
socket  = "/run/kodbox-run/podman.sock"
```

Avbilden hämtas aldrig av sig själv: det som står i `image` måste
finnas på servern i förväg.

`deploy/Containerfile` ger en avbild med Go, Python och git ovanpå
Debian. Bygg den som `kodbox-run` och peka `image` på den:

```bash
cp deploy/Containerfile /var/lib/kodbox-run/ && chown kodbox-run: /var/lib/kodbox-run/Containerfile
systemd-run --user -M kodbox-run@ --wait --pipe podman build -t localhost/kodbox-run:latest -f /var/lib/kodbox-run/Containerfile /var/lib/kodbox-run
```

```toml
image = "localhost/kodbox-run:latest"
```

Containrarna har inget nät, så paket och moduler som koden behöver
måste finnas i avbilden. Lägg till dem i `Containerfile` och bygg om.
Första `go run` i en ny container tar längre tid, eftersom Go bygger
sitt standardbibliotek till `/work`. Så här körs
det på en Debian 13 med Podman 5.4.2.

## Filarkiv (valfritt)

Ett filarkiv som på en BBS: areor med filer som medlemmarna delar med
varandra. Avstängt som standard. Slå på det med `enabled = true` under
`[files]` i `kodbox.toml` och starta om Kodbox. I delad drift måste
även `kodbox-gateway` startas om, och det bryter alla linjer: det är
växeln som tar emot sftp.

- **Areor.** Sysop skapar de vanliga areorna med **N** under **F** i
  huvudmenyn. Alla ser dem. Varje projekt har dessutom en egen area som
  bara medlemmarna ser: **A** i projektet. Sysop ser inte projektens
  areor.
- **Hämta och skicka** gör man med sftp eller scp, mot samma adress och
  med samma nyckel som man ringer upp med:

  ```sh
  sftp kodbox.example.org
  sftp> ls
  sftp> get /verktyg/fil.zip
  sftp> put minfil.zip /verktyg/
  scp kodbox.example.org:/projekt/hello-world/bygge.tar .
  ```

  Kör servern på en annan port än 22: `sftp -P 2222 localhost`.
- **Vem får vad.** Alla får hämta. Att ladda upp slår sysop på per
  konto (S, K, välj konto, F, *Ladda upp filer*). I ett projekts area
  krävs dessutom skrivrätt i projektet.
- **I programmet** bläddrar man bland areor och filer, läser textfiler
  direkt (**L**), söker på namn och beskrivning (**/**) och ser vad som
  kommit sedan sist (**S**). Den som laddade upp en fil skriver dess
  beskrivning (**B**) och kan ta bort den (**T**). Det kan också sysop
  i de vanliga areorna och projektets ägare i projektets.
- **Nya filer** ger en rad i kanalen: projektets kanal för projektets
  area, annars den första vanliga kanalen. De syns också under "Sedan
  sist" på huvudmenyn.
- **Gränser** (standardvärden, ändras under `[files]`): 50 MB per fil,
  200 MB per konto och 2 GB sammanlagt. Högst två sftp-anslutningar åt
  gången per konto, och 30 minuter per anslutning.
- **Godkännande.** Med `approve = true` väntar nya filer i de vanliga
  areorna tills sysop har godkänt dem (**G** på filen). Tills dess ser
  bara uppladdaren och sysop dem. Projektens areor berörs inte.
- **Spara över och byta namn** får samma personer som får ta bort filen,
  om de också får ladda upp. Den gamla filen ligger kvar tills den nya är
  framme, så en överföring som bryts ändrar inget. Beskrivningen följer
  med, och det blir ingen ny rad i kanalen. Filer kan inte flyttas mellan
  areor. Med `approve = true` väntar en ändrad eller omdöpt fil i en
  vanlig area på sysop igen. När någon annan än uppladdaren ändrar en fil
  i en vanlig area loggas det.
- **SHA-256-summan** räknas när filen tas emot och visas på filen, så
  att den som hämtar kan kontrollera den.
- **Till containern.** En fil i projektets area kan kopieras in i `/work`
  i den egna containern för projektet: **C** på filen, när containern är
  igång.

**Som en disk på datorn.** Med [rclone](https://rclone.org) kan arkivet
monteras och användas från Finder, utan macFUSE. **M** under **F** i
huvudmenyn visar kommandona med serverns adress ifylld. Anslutningen bryts
efter 30 minuter, men rclone ansluter igen av sig själv.

På en Mac finns också en ikon som sköter det:

```sh
mac/installera.sh kodbox.example.org
```

Skriptet bygger appen på den egna datorn, lägger den i `~/Applications` och
frågar efter SSH-nyckeln. Det kräver Apples utvecklarverktyg, och att man
har ringt upp Kodbox med ssh en gång, så att serverns nyckel är känd.

- **Klick på ikonen** monterar arkivet i `~/Kodbox` och öppnar mappen. Klick
  igen ger valet att öppna mappen eller koppla från.
- **När appen avslutas** väntar den tills allt som är sparat är skickat.
- **Nekar Kodbox en fil**, till exempel för att den är någon annans, säger
  appen till. Utan appen syns det bara där rclone körs, och filen ser sparad
  ut på den egna datorn. Vid frånkopplingen flyttas filen till mappen
  `~/Kodbox – inte sparat`.
- **Inställningar och logg** ligger i `~/Library/Application Support/Kodbox`.

Kodbox släpper in två sftp-anslutningar per konto, och en monterad disk kan
använda båda. Mappar, tomma filer och filer vars namn börjar med punkt tas
inte emot.

Sftp är här inte operativsystemets. Klienten ser ett träd som bara
finns i Kodbox: en mapp per area, och under `projekt` en mapp per
projekt man är med i. Det går inte att nå serverns filer, skapa mappar
eller ändra rättigheter. Varje sak klienten ber om
kontrolleras i `core` med kontot som det ser ut just då, så ett avstängt
konto eller en borttagen medlem tappar åtkomsten direkt. Innehållet
ligger i `files/` i datamappen under slumpade namn.

**Kopierar man filer till servern får man tänka på vad man delar.**
Kodbox granskar inte innehållet. Ladda bara upp sådant ni har rätt att
sprida.

**Exempelfiler.** `kodbox archive-example <konto>` lägger åtta filer i
areorna `texter` och `nostalgi`: en välkomsttext, ett brev från sysop,
en `FILE_ID.DIZ`, en välkomstskärm i ANSI-färger och lite annat. Kontot
står som uppladdare. Kommandot går att köra flera gånger.

## Ormtornet (valfritt)

Spelet Ormtornet i textform. Kodbox är bara ännu en klient till samma torn
som webbsidan använder, så den som spelar över SSH möter dem som spelar i
webbläsaren. Alla regler och texter finns i Ormtornet. Tryck **O** i
huvudmenyn.

- **Salen** visar tornen som finns. Enter kliver in, **N** reser ett nytt
  torn och **B** öppnar Vandrarens bok, där reglerna och kartans tecken står.
- **I lobbyn** önskar man klass med ↑↓ och mellanslag, röstar om antalet
  AI-spelare med **+** och **-** och trycker Enter när man är redo.
- **Under vandringen:** pilarna går, mellanslag väntar, **A** anfaller,
  **S** tar, **D** dricker, **V** visar väskan, **L** de tidigare rundorna och
  PgDn resten av texten. **T** och det som går att göra i rummet nämns i
  panelen när det gäller.
- **I slutet** står vinnaren överst. Under finns placeringen, krönikan (allas
  böcker), reprisen, epilogen, den egna vandringen och hela tornet i var sin
  flik. Reprisen spelar sig själv: mellanslag pausar, ↑↓ stegar en runda och
  **F** följer nästa vandrare. Enter två gånger går till lobbyn, och där visar
  **R** förra vandringen igen.
- **Bryts något** kommer man tillbaka som samma vandrare: när nätet hackar,
  när Kodbox startas om i delad drift, och från salen om man har lämnat ett
  pågående torn.

**Gemensam vandring i chatten.** `/torn` går in i ett nytt torn med en
vandrare som hela kanalen styr. Var och en röstar om rundans drag: `/norr`,
`/öster`, `/söder`, `/väster` (eller `/n`, `/ö`, `/s`, `/v`), `/ta`, `/anfall`,
`/drick`, `/dra` eller `/vänta`. Det går att ändra sig. Flest röster gäller,
och vid lika det drag som fick en röst först. Draget skickas fem sekunder
efter första rösten, eller två sekunder efter att alla som har röstat de
senaste rundorna är klara. Röstar ingen på två rundor styr tornet, och efter
tio är vandringen slut. `/karta` visar rummen ni har sett, och `/torn sluta`
avslutar (den som startade, eller den som får ta bort rader i kanalen).
Rutan syns för alla i kanalen, men bara den som har Ormtornet påslaget får
rösta. Det finns högst en gemensam vandring åt gången i hela Kodbox, och den
överlever inte en omstart.

Slå på det i `kodbox.toml` och starta om Kodbox (i delad drift räcker
`kodbox-backend`):

```toml
[ormtornet]
server = "https://example.org/ormtornet"
```

Tornväktaren släpper bara in adresser den känner till. Lägg till
`ssh://kodbox` (eller det som står som `origin`) i dess `-origins`, med
kommatecken mellan. Den räknar också per IP-adress, och alla i Kodbox delar
serverns: högst 20 anslutningar, 2 torn samtidigt och 5 nya torn i timmen.

Kontonamn och nycklar skickas aldrig till tornet. Det får ett slumpat märke
per session och ger själv vandraren ett namn. Ändras protokollet säger
Kodbox att det behöver uppdateras. Pröva mot en tornväktare på den egna
datorn så här, det första i Ormtornets mapp:

```bash
go run . -vaktare -addr 127.0.0.1:8790 -origins ssh://kodbox -torn-flaggor "-min 1 -turtid 4s -sol 8"
```

```bash
KODBOX_TOWER=http://127.0.0.1:8790/ormtornet go test -v -run TowerLive ./internal/sshd
```

## Väder (valfritt)

En ruta på huvudmenyn med vädret nu och de närmaste tre dagarna, och fem
dagar under **I**. Prognosen kommer från SMHI:s öppna data och behöver inget
konto. Slå på det i `kodbox.toml` och starta om Kodbox (i delad drift räcker
`kodbox-backend`):

```toml
[weather]
enabled = true
# place     = "Göteborg"
# latitude  = 57.71
# longitude = 11.97
```

Kodbox hämtar prognosen högst en gång i halvtimmen för alla tillsammans, och
bara när någon är inne. Det enda som skickas är koordinaterna. Svarar inte
SMHI visas den senaste prognosen i tolv timmar, och sedan försvinner rutan.
I en låg terminal visas den inte, så att chatten får plats.

## Doors

En door är ett program som får sessionens terminal en stund och lämnar
tillbaka den. Containrarna ovan är byggda så. Egna doors läggs till i
`cmd/kodbox/doors.go` och syns då under D i huvudmenyn, för konton som
har funktionen Doors.

## Backup

```bash
./kodbox backup
```

skriver två filer i `backup/`: en konsistent kopia av databasen
(`kodbox-ÅÅÅÅMMDD-TTMMSS.db`) och projektens kod
(`kodbox-ÅÅÅÅMMDD-TTMMSS-projects.tar.gz`). Är filarkivet påslaget
skrivs också dess filer (`kodbox-ÅÅÅÅMMDD-TTMMSS-files.tar.gz`). Det går
bra medan servern kör.
Anger du en mapp, `./kodbox backup /var/backups/kodbox/`, hamnar filerna där,
och Kodbox egna backuper i mappen som är äldre än `backup_keep_days`
(14 dagar) tas bort. Andra filer i mappen rörs inte.

Återställ genom att stoppa servern, lägga databaskopian som `data/kodbox.db`
och packa upp koden: `tar xzf kodbox-...-projects.tar.gz -C data`.
Filarkivets filer packas upp på samma sätt: `tar xzf kodbox-...-files.tar.gz -C data`.

På en server gör `deploy/kodbox-backup.service` och
`deploy/kodbox-backup.timer` det här varje natt:

```bash
cp deploy/kodbox-backup.* /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now kodbox-backup.timer
```

Backuperna hamnar på samma disk som servern. De skyddar mot misstag och en
trasig databas, men inte mot att disken eller servern försvinner. Kopiera dem
till en annan plats om det ska klaras.

Spara också `data/host_ed25519`. Det är serverns värdnyckel; byts den får alla
användare en varning om att servern har ändrats.

## Databasen

Migreringarna ligger i `internal/store/migrations/` som numrerade SQL-filer och
körs automatiskt när programmet startar. En ny migrering är en ny fil med nästa
nummer, till exempel `0002_anslagstavla.sql`. Ändra aldrig en fil som redan
har körts.

## Tester

```bash
go test ./...
```

Testerna i `internal/sshd` startar en riktig server och ringer upp den med en
SSH-klient och en terminalemulator, så de ser samma skärm som en användare.
Vill du se skärmarna i 80x24 och i en smal mobilterminal:

```bash
go test -v -run Tour ./internal/sshd
```

Samma tester kan köras med växel och program bakom, som på en server med
delad drift:

```bash
KODBOX_TEST_SPLIT=1 go test ./internal/sshd
```

## Så hänger koden ihop

```
cmd/kodbox/        kommandona
internal/
  config/          läser kodbox.toml
  store/           SQLite, migreringar, backup
  core/            reglerna: konton, nycklar, koder, roller, chatt, projekt, logg
  repo/            projektens Git-arkiv: skapa, läsa filer, historik och diff
  files/           filarkivets innehåll på disk
  sysinfo/         serverns operativsystem, processor, minne och disk
  ormtornet/       klienten till spelet Ormtornet
  weather/         väderprognosen från SMHI
  hub/             vilka som är inne, utskick till sessionerna
  limits/          spärrar per IP-adress, konto och tid
  sanitize/        rensar styrkoder ur text från användare
  sshd/            SSH-servern: släpper in en terminal, git mot ett projekt och sftp mot filarkivet
  line/            kör Kodbox för en uppringd terminal, git för en git-klient och sftp mot filarkivet
  relay/           växeln och programmet bakom, för uppdatering utan avbrott
  ui/              gränssnittet, en fil per skärm
```

Tre saker är värda att känna till innan du bygger vidare:

- **Behörighet kontrolleras i `core`.** Varje åtgärd tar reda på vem som ber om
  den och läser kontots roll och status från databasen. Gränssnittet döljer
  menyval, men det är `core` som säger nej.
- **Hubben väntar aldrig på en klient.** Varje session har en egen kö. En
  klient som inte hinner med kopplas ner i stället för att bromsa de andra.
  Utkast i chatten är undantaget: de skickas högst fyra gånger i sekunden per
  person och hoppas över för en session som ligger efter.
- **En ny funktion** (privata meddelanden, anslagstavla, doors) är en ny
  migrering, nya metoder i `core`, en ny skärm i `ui/` och en rad i
  `menuItems` i `ui/menu.go`. Ska sysop kunna slå av och på den per konto
  läggs den också i listan i `core/features.go`.
- **Det som bara vissa får se har en mottagarlista.** Händelser från en
  projektkanal eller ett projekt skickas av hubben bara till medlemmarnas
  sessioner.

## På en server

Kodbox är en enda binär. Bygg den för Linux:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o kodbox-linux-amd64 ./cmd/kodbox
```

På servern:

- binären ligger i `/usr/local/bin/kodbox`
- konfigen i `/etc/kodbox/kodbox.toml`, med `listen = ":22"` och
  `data_dir = "/var/lib/kodbox"`
- programmet körs som användaren `kodbox` och får lyssna på port 22 utan att
  vara root

Serverns egen SSH för administration ligger då på en annan port, till exempel
2222. Flytta den dit och prova att logga in innan du tar port 22 i bruk.

Kommandon på servern körs som användaren `kodbox`, så att filerna får rätt
ägare:

```bash
runuser -u kodbox -- kodbox -config /etc/kodbox/kodbox.toml invite
```

Det finns två sätt att köra Kodbox som tjänst.

### Enkelt: ett program

`deploy/kodbox.service` kör `kodbox serve`. Uppdatera genom att byta binären
och köra `systemctl restart kodbox`. Alla som är inne får veta att Kodbox
startas om och måste ringa upp igen.

### Delat: uppdatera utan att bryta linjerna

Här är Kodbox två tjänster med samma binär och samma konfig:

- `deploy/kodbox-gateway.service` kör `kodbox gateway`, växeln. Den håller
  SSH-anslutningarna och skickar bara tangenter och skärmtext vidare. Den
  öppnar aldrig databasen.
- `deploy/kodbox-backend.service` kör `kodbox backend`, resten av Kodbox.

De möts på en unix-socket (`kodbox.sock` i `data_dir`) som bara användaren
`kodbox` kommer åt.

Uppdatera så här:

```bash
install -m 755 kodbox-linux-amd64 /usr/local/bin/kodbox
systemctl restart kodbox-backend
```

Använd `install` och inte `cp`: växeln kör fortfarande den gamla binären, och
`install` byter filen utan att störa den.

De som är inne ser "Ett ögonblick, Kodbox uppdateras ..." och kommer sedan
tillbaka till samma skärm i den nya versionen, utan att ringa upp igen. Bra
att veta:

- **Man kommer tillbaka dit man var.** I chatten är det samma kanal, samma
  halvskrivna rad och lika långt uppbläddrat. Undermenyer och halvfyllda
  formulär i sysop-menyn och Mina nycklar börjar om från sin första sida.
  Läsmärken för "Sedan sist" sparas först.
- **Det man skriver under bytet kastas**, så att det inte hamnar i fel meny.
- **Växeln väntar i 60 sekunder** (`restart_wait_seconds`). Är programmet inte
  tillbaka då läggs linjen på. Den som ringer upp under bytet får vänta på
  samma sätt.
- **Kraschar programmet** hålls linjerna också, och systemd startar det
  igen. Då vet ingen var sessionerna stod, så alla hamnar i huvudmenyn.
- **En pågående `git clone`, `git push` eller sftp-överföring avbryts** och får göras om.
  Där hålls ingen linje.
- **Gränser i minnet börjar om**, till exempel antal chattrader per tidsenhet.
- **Växeln själv går inte att uppdatera utan avbrott.**
  `systemctl restart kodbox-gateway` bryter alla linjer. Det behövs bara när
  något i `internal/sshd` eller `internal/relay` har ändrats, eller
  inställningarna `listen` och gränserna för anslutningar.

Byt från den enkla tjänsten till den delade:

```bash
systemctl disable --now kodbox
systemctl enable --now kodbox-backend kodbox-gateway
```
