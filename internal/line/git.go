package line

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"kodbox/internal/core"
)

// De två kommandon som en git-klient kör över SSH. Inga andra kommandon
// släpps igenom, och även de här körs aldrig som klienten skrev dem:
// Kodbox slår upp projektet och startar git själv.
const (
	GitUpload  = "git-upload-pack"  // git clone, git fetch
	GitReceive = "git-receive-pack" // git push
)

// GitCall är en git-klient som vill hämta från eller skicka till ett
// projekt. Nyckeln är redan kontrollerad av SSH-servern.
type GitCall struct {
	Key     ssh.PublicKey
	Client  string // det gränser räknas per
	Service string // GitUpload eller GitReceive
	Project string // projektets namn

	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	Context context.Context
}

// ParseGit tolkar kommandot från en SSH-klient. Bara de två
// git-kommandona med exakt ett projektnamn godkänns.
func ParseGit(command []string) (service, project string, ok bool) {
	if len(command) == 3 && command[0] == "git" {
		command = []string{"git-" + command[1], command[2]}
	}
	if len(command) != 2 || (command[0] != GitUpload && command[0] != GitReceive) {
		return "", "", false
	}
	name := strings.TrimSuffix(strings.Trim(command[1], "/"), ".git")
	name, err := core.CleanProjectName(name)
	if err != nil {
		return "", "", false
	}
	return command[0], name, true
}

// Git kör en hämtning eller en push och ger kommandots slutkod.
// Behörigheten avgörs av core: kontot ska vara med i projektet, och för
// att skicka kod krävs skrivrätt.
func (s *Server) Git(call GitCall) int {
	refuse := func(text string) int {
		fmt.Fprintln(call.Stderr, "Kodbox: "+text)
		return 1
	}
	write := call.Service == GitReceive
	if call.Service != GitUpload && !write {
		return refuse("okänt kommando.")
	}
	account, err := s.core.Login(call.Key)
	switch {
	case errors.Is(err, core.ErrUnknownKey):
		return refuse("okänd nyckel. Ring upp med ssh och skaffa ett konto först.")
	case errors.Is(err, core.ErrDisabled):
		return refuse("kontot är avstängt.")
	case err != nil:
		s.log.Error("git: inloggning", "fel", err)
		return refuse("tekniskt fel. Försök igen senare.")
	}
	p, err := s.core.GitAccess(account.ID, call.Project, write)
	switch {
	case errors.Is(err, core.ErrReadOnly):
		return refuse("du har bara läsrätt i " + call.Project + ".")
	case errors.Is(err, core.ErrFeatureOff):
		return refuse("projekt är inte påslaget för ditt konto.")
	case err != nil:
		// Samma svar om projektet saknas som om man inte är med i det,
		// så att ingen kan ta reda på vilka projekt som finns.
		return refuse("hittar inget projekt " + call.Project + " som du är med i.")
	}

	if !s.gitPerAccount.Acquire(account.Name) {
		return refuse("du har redan flera hämtningar eller pushar igång. Vänta på dem.")
	}
	defer s.gitPerAccount.Release(account.Name)
	if !s.gitTotal.Acquire("alla") {
		return refuse("det är många som hämtar och skickar kod just nu. Försök igen om en stund.")
	}
	defer s.gitTotal.Release("alla")

	limit := int64(s.cfg.Limits.ProjectMaxMB) << 20
	if write {
		if size, err := s.repos.Size(p.ID); err == nil && size >= limit {
			return refuse(fmt.Sprintf("projektet har nått gränsen på %d MB.", s.cfg.Limits.ProjectMaxMB))
		}
	}
	before, _ := s.repos.Refs(p.ID)

	ctx, cancel := context.WithTimeout(call.Context, time.Duration(s.cfg.Limits.GitMinutes)*time.Minute)
	defer cancel()
	stop := context.AfterFunc(s.stopping, cancel) // programmet stängs
	defer stop()

	// Inställningarna ges på kommandoraden, så att de gäller även om
	// arkivets egen konfig skulle ha ändrats: inga program i arkivet
	// körs, historia skrivs inte över, grenar tas inte bort och en push
	// får inte vara större än gränsen.
	cmd := exec.CommandContext(ctx, "git",
		"-c", "core.hooksPath="+os.DevNull,
		"-c", "receive.denyNonFastForwards=true",
		"-c", "receive.denyDeletes=true",
		"-c", fmt.Sprintf("receive.maxInputSize=%d", limit),
		"-c", "uploadpack.allowFilter=false",
		strings.TrimPrefix(call.Service, "git-"), s.repos.Path(p.ID))
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.DevNull, "LANG=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = call.Stdin, call.Stdout, call.Stderr
	cmd.WaitDelay = 3 * time.Second // vänta inte för evigt på en klient som inte stänger

	started := time.Now()
	err = cmd.Run()
	exit := 0
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		exit = max(exitErr.ExitCode(), 1)
	case errors.Is(err, exec.ErrNotFound):
		s.log.Error("git är inte installerat på servern")
		return refuse("git är inte installerat på servern. Säg till sysop.")
	case err != nil:
		exit = 1
	}
	s.log.Info("git", "konto", account.Name, "projekt", p.Name, "kommando", call.Service,
		"slutkod", exit, "tid", time.Since(started).Round(time.Millisecond))

	if write {
		s.recordPush(account, p, before)
	}
	return exit
}

// recordPush jämför grenarna före och efter en push och antecknar det
// som ändrades, så att medlemmarna ser det i "Sedan sist".
func (s *Server) recordPush(account core.Account, p core.Project, before map[string]string) {
	after, err := s.repos.Refs(p.ID)
	if err != nil {
		return
	}
	for branch, hash := range after {
		if before[branch] == hash {
			continue
		}
		count, subject, err := s.repos.NewCommits(p.ID, before[branch], hash)
		if err != nil || count == 0 {
			continue
		}
		if _, err := s.core.RecordPush(account.ID, p.ID, branch, count, subject); err != nil {
			s.log.Error("git: anteckna push", "fel", err)
		}
	}
}
