package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/sanitize"
	"kodbox/internal/sysinfo"
)

// whatsNew är de senast tillagda funktionerna, nyast först. Lägg till en
// rad här när något nytt är klart. Short ska rymmas i rutan på
// huvudmenyn, högst 26 tecken.
var whatsNew = []struct{ Date, Short, Text string }{
	{"2026-12-31", "GitHub-nytt i chatten", "Projektets ägare kan låta Kodbox bevaka arkivet på GitHub. Nya commits hämtas inom några minuter och skrivs i projektets kanal. Tryck G i ett projekt och sedan B."},
	{"2026-12-27", "Kommandon i chatten", "Skriv / i chatten, så visas en ruta med kommandon och exempel. Den visar färre ju mer du skriver, och försvinner när du skickar eller suddar."},
	{"2026-12-27", "Vandra ihop i chatten", "Skriv /torn i chatten, så går kanalen in i Ormtornet med en gemensam vandrare. Rösta om varje drag med /norr, /öster, /söder, /väster, /ta eller /anfall. Flest röster gäller. /karta visar rummen ni har sett."},
	{"2026-12-27", "Rullningslist i chatten", "En list till höger om chattraderna visar var i historiken du är. Bläddra med PgUp och PgDn, eller pil upp och ner. I en smal terminal visas den inte."},
	{"2026-12-27", "Film i chatten", "Skriv /film [' ' * x + '>o)' for x in range(30)] i chatten, så spelas varje text i listan upp som en bild för alla som är inne. Kräver Köra kod, precis som /python."},
	{"2026-12-27", "Räkna i chatten", "Skriv /räkna 1250 * 1,25 i chatten, så ser alla i kanalen svaret. Procent, potenser, parenteser och sqrt fungerar också."},
	{"2026-12-27", "Python i chatten", "Skriv /python 2**64 i chatten, så körs raden i en tom engångscontainer utan nät och alla i kanalen ser svaret. Kräver att sysop har slagit på Köra kod för dig."},
	{"2026-12-27", "Tärning och omröstning", "I chatten går det att slå tärning (/tärning 2t6), singla slant (/slant), rösta (/fråga Fika? ja, nej) och visa vad man gör (/jag dansar). Skriv /hjälp i chatten för alla kommandon. Projektkanaler där inget har hänt på ett dygn döljs, och /kanaler visar alla."},
	{"2026-12-27", "Användarlista i chatten", "Till höger i chatten står vilka som är inne just nu. De som är borta står sist, med orsaken om de har sagt någon. I en smal terminal står namnen på en rad överst."},
	{"2026-12-27", "Anslagstavla", "Sätt upp lappar som alla ser och kan svara på. Tryck A på huvudmenyn. De senaste lapparna syns också i en ruta där. Efter 90 dagar utan svar flyttas en lapp till de gamla, där den går att söka fram."},
	{"2026-12-27", "Pling när någon ringer", "Låt terminalen plinga när någon annan ringer upp Kodbox. Tryck V på huvudmenyn och sedan P. Hörs inget är ljudet avstängt i din terminal."},
	{"2026-12-27", "Se vad andra gör", "Under hälsningen på huvudmenyn står vad de andra som är inne gör: chattar, kodar eller vandrar i Ormtornet. Det syns också under Vilka är inne. Vilket projekt, vilken fil eller vilket brev det gäller visas aldrig."},
	{"2026-12-27", "Spara i filarkivet", "Dina filer i filarkivet går att spara över och byta namn på med sftp. Med rclone blir arkivet en disk på din egen dator: tryck F och sedan M för att se hur."},
	{"2026-12-27", "Väder på huvudmenyn", "Vädret nu och de närmaste tre dagarna står i en ruta på huvudmenyn, med prognosen från SMHI. Fem dagar finns här under Info."},
	{"2026-12-27", "Ormtornet", "Vandra i Ormtornet från terminalen, i samma torn som de som spelar på webben. Ta så mycket skatt du vågar och gå ut innan solen går ner. Tryck O i huvudmenyn, om spelet är påslaget på servern."},
	{"2026-12-27", "Kodkontroll för Python", "Editorn visar de vanligaste syntaxfelen i Python när du slutar skriva. Ctrl+N går till felet, och frågar annars riktiga Python i en container."},
	{"2026-12-27", "Provkör från editorn", "Ctrl+P kör projektets kommando med det du inte har sparat än, och visar resultatet under koden bara för dig. Ctrl+N går till nästa fel."},
	{"2026-12-27", "Hitta i projektet", "Editorn fyller i ord med Tab, listar filens funktioner med Ctrl+T, går till definitionen med Ctrl+D och söker i alla filer. Ctrl+Q visar alla tangenter."},
	{"2026-12-27", "Kodkontroll för Go", "Editorn visar syntaxfel i Go-filer när du slutar skriva. Ctrl+N går till nästa fel och Ctrl+L formaterar som gofmt."},
	{"2026-12-27", "Ångra och sök i editorn", "Ctrl+Z ångrar det du själv har skrivit, Ctrl+F söker och ersätter, Ctrl+G går till en rad och Ctrl+U kommenterar. Indraget följer filens stil."},
	{"2026-12-27", "Chattruta på menyn", "Huvudmenyn visar de senaste raderna i chatten i en ruta, med vilka som skriver just nu. Tryck C för att svara. I en smal terminal står det som förut under Sedan sist."},
	{"2026-12-27", "Filarkiv", "Areor med filer som alla delar, och en egen area per projekt. Hämta och skicka med sftp och samma nyckel som du ringer upp med. Sysop slår på uppladdning per medlem. Tryck F i huvudmenyn eller A i ett projekt."},
	{"2026-12-27", "Borta-markering", "Den som inte har rört tangentbordet på en stund visas som borta, i chatten och under Vilka är inne. Skriv /borta lunch i chatten för att säga det själv. Första tangenten tar dig tillbaka."},
	{"2026-12-27", "Olästa syns överallt", "Uppe till höger står det när någon har skrivit i chatten, var du än är. I chatten ser du vilka som är inne just nu."},
	{"2026-12-27", "Provkör med ett tryck", "Kör projektets kommando, till exempel testerna, i en engångscontainer. Resultatet visas i projektets kanal för alla medlemmar. Ägaren väljer kommandot. Tryck P i ett projekt."},
	{"2026-12-27", "Köra kod i container", "Kör ett projekts kod i en egen isolerad container, med terminal. Inget nät, och inget förs tillbaka till projektet. Sysop slår på det per medlem. Tryck R i ett projekt."},
	{"2026-12-27", "E-post", "Läs och skriv e-post från din egen brevlåda med ett applösenord. Kodbox lagrar inga brev. Sysop slår på det per medlem. Tryck E i huvudmenyn."},
	{"2026-12-27", "GitHub i projekten", "Koppla ett projekt till GitHub: hämta, skicka, pull requests och ärenden med din egen token. Sysop slår på det per medlem. Tryck G i ett projekt."},
	{"2026-12-27", "Gemensam editor", "Redigera filer i projekten tillsammans: alla ser samma text och varandras markörer. Tryck E på en fil eller N för en ny. Ctrl+S sparar som en commit."},
	{"2026-12-27", "Projekt med Git", "Projekt med eget Git-arkiv, medlemmar och kanal. Bläddra i filer och historik, och hämta och skicka kod med git över samma SSH-nyckel."},
	{"2026-12-27", "Funktioner per medlem", "Sysop väljer vilka funktioner varje medlem har: projekt, och senare GitHub och e-post."},
	{"2026-12-27", "Samma skärm vid omstart", "När Kodbox uppdateras kommer du tillbaka dit du var, med din halvskrivna rad kvar."},
	{"2026-12-27", "Levande skrivande", "I chatten ser andra vad du skriver medan du skriver. Ctrl+T eller /skriv döljer det."},
	{"2026-12-27", "Uppdatering utan avbrott", "Kodbox kan uppdateras utan att någon tappar linjen."},
	{"2026-12-26", "Svensk tid", "Alla klockslag visas i svensk tid."},
}

// box ritar en ruta med rubrik i överkanten. Raderna kapas till rutans
// bredd, och rutan får exakt den höjd som antalet rader ger.
func box(title string, lines []string, width int) string {
	inner := max(width-4, 1)
	title = ansi.Truncate(title, max(inner-2, 1), "…")
	top := styleDim.Render("╭─ ") + styleTitle.Render(title) + styleDim.Render(" "+strings.Repeat("─", max(width-5-lipgloss.Width(title), 0))+"╮")
	out := []string{top}
	for _, line := range lines {
		line = ansi.Truncate(line, inner, "…")
		pad := strings.Repeat(" ", max(inner-lipgloss.Width(line), 0))
		out = append(out, styleDim.Render("│ ")+line+pad+styleDim.Render(" │"))
	}
	return strings.Join(append(out, styleDim.Render("╰"+strings.Repeat("─", max(width-2, 0))+"╯")), "\n")
}

func decimal(v float64) string {
	return strings.Replace(fmt.Sprintf("%.2f", v), ".", ",", 1)
}

// freeOf skriver "3,1 av 3,7 GB ledigt" med enheten en gång när den är
// samma för båda talen.
func freeOf(free, total uint64) string {
	f, t := sysinfo.Size(free), sysinfo.Size(total)
	if fUnit, tUnit := f[strings.LastIndex(f, " "):], t[strings.LastIndex(t, " "):]; fUnit == tUnit {
		f = strings.TrimSuffix(f, fUnit)
	}
	return f + " av " + t + " ledigt"
}

// serverLines är uppgifterna om servern, en per rad. short ger en
// kortare form som ryms i rutan på huvudmenyn.
func serverLines(e *env, short bool) []string {
	if e.deps.Server == nil {
		return nil
	}
	info := e.deps.Server()
	label := func(name, value string) string { return styleDim.Render(fmt.Sprintf("%-6s", name)) + value }
	cores := "kärnor"
	if info.CPUs == 1 {
		cores = "kärna"
	}
	cpu := fmt.Sprintf("%d %s", info.CPUs, cores)
	if info.Load >= 0 {
		cpu += " · last " + decimal(info.Load)
	}
	// I rutan på huvudmenyn ryms ungefär tjugo tecken per rad, så där
	// visas den korta formen. Info visar allt.
	name, free := sanitize.Line(info.OS), freeOf
	if short {
		name = shortOS(name)
		free = func(free, _ uint64) string { return sysinfo.Size(free) + " ledigt" }
	}
	lines := []string{label("OS", name), label("CPU", cpu)}
	if info.MemTotal > 0 {
		lines = append(lines, label("Minne", free(info.MemFree, info.MemTotal)))
	} else {
		lines = append(lines, label("Minne", "okänt"))
	}
	lines = append(lines, label("Disk", free(info.DiskFree, info.DiskTotal)))
	if !short {
		lines = append(lines, label("Igång", "sedan "+clock(info.Started)+" ("+since(info.Started)+")"))
	}
	return lines
}

// shortOS kortar systemets namn: "Debian GNU/Linux 13 (trixie)" blir
// "Debian 13".
func shortOS(name string) string {
	if i := strings.Index(name, " ("); i > 0 {
		name = name[:i]
	}
	return strings.Replace(name, " GNU/Linux", "", 1)
}

func since(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d tim", int(d.Hours()))
	}
	return fmt.Sprintf("%d dagar", int(d.Hours()/24))
}

// boxes är de två rutorna på huvudmenyn, sida vid sida: servern och det
// senaste i Kodbox. De ryms bara i en bred terminal; i en smal finns
// samma uppgifter under Info.
func boxes(e *env, width int) string {
	if width < 56 || e.deps.Server == nil {
		return ""
	}
	each := (width - 1) / 2
	var news []string
	for i, n := range whatsNew {
		if i == 4 {
			break
		}
		news = append(news, styleGood.Render("•")+" "+n.Short)
	}
	left := box("Servern", serverLines(e, true), each)
	right := box("Nytt i Kodbox", news, width-1-each)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right)
}

// info visar uppgifterna om servern och de senast tillagda funktionerna
// i sin helhet.
type info struct {
	env   *env
	pager pager
}

func newInfo(e *env) *info { return &info{env: e} }

func (i *info) title() string      { return "Info" }
func (i *info) hints() string      { return hintLine(hint("↑↓", "bläddra"), hint("Esc", "tillbaka")) }
func (i *info) position() Position { return Position{Screen: "info"} }
func (i *info) init() tea.Cmd      { return i.tick() }
func (i *info) tick() tea.Cmd {
	return tea.Tick(10*time.Second, func(time.Time) tea.Msg { return infoTick{i} })
}

type infoTick struct{ owner *info }

func (i *info) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case infoTick:
		if msg.owner == i {
			return i, i.tick() // ritar om med färska uppgifter
		}
	case tea.KeyPressMsg:
		if msg.String() == "esc" || msg.String() == "q" || msg.String() == "enter" {
			return i, goTo(newMenu)
		}
		i.pager.update(msg, i.env.bodyHeight())
	}
	return i, nil
}

func (i *info) view() string {
	e := i.env
	lines := append(weatherLines(e), styleTitle.Render("Servern"))
	for _, line := range serverLines(e, false) {
		lines = append(lines, "  "+ansi.Truncate(line, max(e.width-2, 1), "…"))
	}
	lines = append(lines, "", styleTitle.Render("Nytt i Kodbox"))
	for _, n := range whatsNew {
		lines = append(lines, "  "+styleGood.Render("•")+" "+styleBold.Render(n.Short)+styleDim.Render("  "+n.Date))
		for _, row := range strings.Split(lipgloss.Wrap(n.Text, max(e.width-4, 10), ""), "\n") {
			lines = append(lines, "    "+strings.TrimRight(row, " "))
		}
	}
	i.pager.lines = lines
	return i.pager.view(e.width, e.bodyHeight())
}
