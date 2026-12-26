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
| **V** | Huvudmenyn | Vilka som är inne just nu |
| **N** | Huvudmenyn | Mina nycklar |
| **S** | Huvudmenyn | Sysop-menyn (bara sysop) |
| **L** | Huvudmenyn | Lägg på |
| Tab | Chatten | Byt kanal |
| PgUp/PgDn, ↑↓ | Chatten | Bläddra i historiken |
| `/radera` | Chatten | Välj en rad att ta bort (bara sysop) |
| Esc | Överallt | Tillbaka |
| Ctrl+C | Överallt | Lägg på |

Sysop kan skapa inbjudningskoder och kanaler, stänga av och öppna konton och
läsa loggen över vad sysopar har gjort. Att stänga av ett konto bryter dess
pågående sessioner direkt.

## Kommandon

```
kodbox [-config fil] <kommando>

serve                       starta servern
sysop <namn> <nyckelfil>    skapa ett sysop-konto med en publik SSH-nyckel
invite                      skapa en inbjudningskod
migrate                     kör databasmigreringar och visa version
backup [fil]                skriv en kopia av databasen
```

## Konfiguration

Utan konfigfil gäller standardvärdena. Vill du ändra något:

```bash
cp kodbox.example.toml kodbox.toml
```

I filen ställer du in adress, datamapp och alla gränser: anslutningar per
IP-adress, oregistrerade anslutningar, kodförsök, sessioner per konto och
chattrader per tidsenhet. Kommentarerna i filen förklarar varje rad.

`kodbox.toml`, `data/` (databas och värdnyckel) och `backup/` ligger i
`.gitignore` och ska aldrig checkas in.

## Backup

```bash
./kodbox backup
```

skriver en konsistent kopia till `backup/kodbox-ÅÅÅÅMMDD-TTMMSS.db`. Det går
bra medan servern kör. Återställ genom att stoppa servern och lägga kopian
som `data/kodbox.db`.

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

## Så hänger koden ihop

```
cmd/kodbox/        kommandona
internal/
  config/          läser kodbox.toml
  store/           SQLite, migreringar, backup
  core/            reglerna: konton, nycklar, koder, roller, chatt, logg
  hub/             vilka som är inne, utskick till sessionerna
  limits/          spärrar per IP-adress, konto och tid
  sanitize/        rensar styrkoder ur text från användare
  sshd/            SSH-servern
  ui/              gränssnittet, en fil per skärm
```

Tre saker är värda att känna till innan du bygger vidare:

- **Behörighet kontrolleras i `core`.** Varje åtgärd tar reda på vem som ber om
  den och läser kontots roll och status från databasen. Gränssnittet döljer
  menyval, men det är `core` som säger nej.
- **Hubben väntar aldrig på en klient.** Varje session har en egen kö. En
  klient som inte hinner med kopplas ner i stället för att bromsa de andra.
- **En ny funktion** (privata meddelanden, anslagstavla, projekt, doors) är
  en ny migrering, nya metoder i `core`, en ny skärm i `ui/` och en rad i
  `menuItems` i `ui/menu.go`.

## På en server

Kodbox är en enda binär. Bygg den för Linux:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o kodbox-linux-amd64 ./cmd/kodbox
```

På servern:

- binären ligger i `/usr/local/bin/kodbox`
- konfigen i `/etc/kodbox/kodbox.toml`, med `listen = ":22"` och
  `data_dir = "/var/lib/kodbox"`
- tjänsten är `deploy/kodbox.service`, som kör programmet som användaren
  `kodbox` och låter det lyssna på port 22 utan att vara root

Serverns egen SSH för administration ligger då på en annan port, till exempel
2222. Flytta den dit och prova att logga in innan du tar port 22 i bruk.

Kommandon på servern körs som användaren `kodbox`, så att filerna får rätt
ägare:

```bash
runuser -u kodbox -- kodbox -config /etc/kodbox/kodbox.toml invite
```

Uppdatera genom att byta binären och köra `systemctl restart kodbox`. De som
är inne får veta att Kodbox startas om.
