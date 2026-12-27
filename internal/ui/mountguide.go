package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// mountGuide är anvisningen för att få filarkivet som en disk på sin
// egen dator, bruten till bredden. Kommandona står på egna rader, så att
// de går att kopiera.
func mountGuide(host string, width int) []string {
	var lines []string
	wrapped := func(text, indent string, style lipgloss.Style) {
		for _, row := range strings.Split(lipgloss.Wrap(text, max(width-len(indent), 10), ""), "\n") {
			lines = append(lines, indent+style.Render(strings.TrimRight(row, " ")))
		}
	}
	head := func(text string) {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		wrapped(text, "", styleTitle)
	}
	text := func(s string) { wrapped(s, "", lipgloss.NewStyle()) }
	command := func(rows ...string) {
		for _, row := range rows {
			wrapped(row, "  ", styleBold)
		}
	}

	text("Arkivet kan ligga som en disk på din egen dator, så att du drar och släpper filer. Det görs med programmet rclone och samma nyckel som du ringer upp med. Kommandona skriver du på din dator, inte här.")

	head("1. En gång: installera och ställ in")
	command("brew install rclone")
	text("Det är för Mac. Annars: rclone.org/install")
	command("rclone config create kodbox sftp host "+host+" user kodbox \\", "  key_file ~/.ssh/id_ed25519 shell_type none connections 2")
	text("Byt ut nyckelns namn om din heter något annat.")

	head("2. Montera på Mac")
	command("mkdir -p ~/Kodbox", "rclone nfsmount kodbox: ~/Kodbox \\", "  --vfs-cache-mode full --dir-cache-time 10s")
	text("Låt fönstret vara öppet. Arkivet finns nu i mappen Kodbox i din hemmapp.")

	head("3. Koppla från på Mac")
	command("umount ~/Kodbox")
	text("Skriv det i ett annat fönster. Vänta tio sekunder efter att du har sparat, så att allt hinner skickas.")

	head("Ikon för Mac")
	text("Det finns en ikon som gör steg 2 och 3 när du klickar på den, väntar in det som ska skickas och säger till om en fil inte togs emot. Den installeras med mac/installera.sh i Kodbox källkod. Fråga sysop.")

	head("Windows och Linux (inte provat)")
	command("rclone mount kodbox: K: --vfs-cache-mode full")
	text("På Windows behövs också WinFsp. På Linux skriver du en tom mapp i stället för K:")

	head("Bra att veta")
	for _, s := range []string{
		"Alla får hämta. För att spara måste sysop ha slagit på uppladdning för ditt konto.",
		"Du kan ändra, byta namn på och ta bort dina egna filer, inte andras.",
		"Säger Kodbox nej ser filen ändå sparad ut på din dator. Felet står i fönstret där rclone körs.",
		"Filerna måste ligga i en area. Mappar, tomma filer och namn som börjar med punkt tas inte emot.",
	} {
		start := len(lines)
		wrapped(s, "  ", lipgloss.NewStyle())
		lines[start] = styleGood.Render("•") + " " + strings.TrimPrefix(lines[start], "  ")
	}
	return lines
}
