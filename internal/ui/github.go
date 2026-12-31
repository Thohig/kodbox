package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"kodbox/internal/core"
	"kodbox/internal/ghwatch"
	"kodbox/internal/hub"
	"kodbox/internal/repo"
	"kodbox/internal/sanitize"
)

type gitHubMode int

const (
	gitHubOverview gitHubMode = iota
	gitHubToken               // skriver in en token
	gitHubRepo                // skriver in arkivets namn
	gitHubForget              // ta bort token?
)

// gitHubDone är svaret från något som gjordes mot GitHub i bakgrunden.
type gitHubDone struct {
	message string
	lines   []string
	err     error
}

// gitHub är projektets koppling till GitHub: medlemmens token,
// projektets arkiv, och hämta och skicka.
type gitHub struct {
	env     *env
	id      int64
	p       core.Project
	gone    bool
	mode    gitHubMode
	input   textinput.Model
	busy    string // vad som pågår, tomt = inget
	message string
	good    bool
	lines   []string
	token   core.SecretInfo
	hasKey  bool
	who     core.GitHubIdentity
	ctx     context.Context
	cancel  context.CancelFunc
}

func newGitHub(e *env, projectID int64) *gitHub {
	g := &gitHub{env: e, id: projectID}
	g.ctx, g.cancel = context.WithCancel(context.Background())
	g.reload()
	return g
}

func (g *gitHub) reload() {
	c, me := g.env.deps.Core, g.env.account.ID
	p, err := c.Project(me, g.id)
	if err != nil || c.GitHubEnabled(me) != nil || g.env.deps.GitHub == nil {
		g.gone = true
		return
	}
	g.p = p
	g.token, err = c.SecretInfo(me, core.SecretGitHub)
	g.hasKey = err == nil
	g.who, _ = c.GitHubIdentityOf(me)
}

func (g *gitHub) close()             { g.cancel() }
func (g *gitHub) title() string      { return g.p.Name + " · GitHub" }
func (g *gitHub) position() Position { return Position{Screen: "github", Project: g.id} }

func (g *gitHub) hints() string {
	switch {
	case g.busy != "":
		return hintLine(hint("Esc", "avbryt"))
	case g.mode == gitHubToken || g.mode == gitHubRepo:
		return hintLine(hint("Enter", "spara"), hint("Esc", "avbryt"))
	case g.mode == gitHubForget:
		return hintLine(hint("J", "ja"), hint("N", "nej"))
	}
	return hintLine(hint("Esc", "projektet"))
}

func (g *gitHub) back() tea.Cmd {
	id := g.id
	return goTo(func(e *env) *project { return newProject(e, id) })
}

// run gör något mot GitHub utan att skärmen står still under tiden.
func (g *gitHub) run(what string, work func(ctx context.Context) gitHubDone) tea.Cmd {
	g.busy, g.message, g.lines = what, "", nil
	ctx := g.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return work(ctx)
	}
}

func (g *gitHub) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case gitHubDone:
		g.busy = ""
		g.reload()
		g.lines = msg.lines
		g.message, g.good = msg.message, true
		if msg.err != nil {
			g.message, g.good = gitHubError(msg.err), false
		}
		return g, nil
	case hub.ChannelsChanged, hub.AccountChanged:
		if g.busy == "" {
			g.reload()
		}
		return g, nil
	case tea.PasteMsg:
		if g.busy == "" && (g.mode == gitHubToken || g.mode == gitHubRepo) {
			var cmd tea.Cmd
			g.input, cmd = g.input.Update(msg)
			return g, cmd
		}
		return g, nil
	case tea.KeyPressMsg:
		if g.gone {
			return g, g.back()
		}
		if g.busy != "" {
			if msg.String() == "esc" {
				// Avbryter det som pågår. Svaret kommer som ett fel.
				g.cancel()
				g.ctx, g.cancel = context.WithCancel(context.Background())
			}
			return g, nil
		}
		switch g.mode {
		case gitHubToken, gitHubRepo:
			return g, g.updateInput(msg)
		case gitHubForget:
			g.mode = gitHubOverview
			if strings.ToLower(msg.String()) == "j" {
				err := g.env.deps.Core.DeleteSecret(g.env.account.ID, core.SecretGitHub)
				g.reload()
				g.message, g.good = "Din token är borttagen ur Kodbox. Ta också bort den hos GitHub om den inte ska användas mer.", true
				if err != nil {
					g.message, g.good = gitHubError(err), false
				}
			}
			return g, nil
		}
		return g, g.key(msg)
	}
	return g, nil
}

func (g *gitHub) key(msg tea.KeyPressMsg) tea.Cmd {
	g.message, g.lines = "", nil
	switch strings.ToLower(msg.String()) {
	case "esc":
		return g.back()
	case "t":
		g.mode = gitHubToken
		g.input = newInput("Token: ", 400)
		g.input.EchoMode = textinput.EchoPassword
	case "x":
		if g.hasKey {
			g.mode = gitHubForget
		}
	case "a":
		if g.p.Role == core.ProjectOwner {
			g.mode = gitHubRepo
			g.input = newInput("Arkiv (ägare/namn, tomt = koppla loss): ", 150)
			g.input.SetValue(g.p.GitHubRepo)
			g.input.CursorEnd()
		}
	case "h":
		if g.ready() && g.p.Role.CanWrite() {
			return g.sync(true, false)
		}
	case "s":
		if g.ready() && g.p.Role.CanWrite() {
			return g.sync(false, false)
		}
	case "b":
		if g.p.Role != core.ProjectOwner || (!g.ready() && !g.p.GitHubWatch) {
			return nil
		}
		if !g.p.GitHubWatch {
			return g.sync(true, true)
		}
		err := g.env.deps.Core.SetGitHubWatch(g.env.account.ID, g.id, false)
		g.reload()
		g.message, g.good = "Bevakningen är av.", true
		if err != nil {
			g.message, g.good = gitHubError(err), false
		}
	case "p":
		if g.ready() {
			id := g.id
			return goTo(func(e *env) *gitHubItems { return newGitHubItems(e, id, true) })
		}
	case "i":
		if g.ready() {
			id := g.id
			return goTo(func(e *env) *gitHubItems { return newGitHubItems(e, id, false) })
		}
	}
	return nil
}

// ready säger om det finns både token och arkiv.
func (g *gitHub) ready() bool { return g.hasKey && g.p.GitHubRepo != "" }

func (g *gitHub) updateInput(msg tea.KeyPressMsg) tea.Cmd {
	e, c, me := g.env, g.env.deps.Core, g.env.account.ID
	switch msg.String() {
	case "esc":
		g.mode = gitHubOverview
		g.input.SetValue("")
		return nil
	case "enter":
		value := strings.TrimSpace(g.input.Value())
		g.input.SetValue("") // token ska inte ligga kvar i skärmens minne
		mode := g.mode
		g.mode = gitHubOverview
		client, id := e.deps.GitHub, g.id
		if mode == gitHubToken {
			if value == "" {
				return nil
			}
			return g.run("Frågar GitHub vem token tillhör", func(ctx context.Context) gitHubDone {
				user, err := client.User(ctx, value)
				if err != nil {
					return gitHubDone{err: err}
				}
				err = c.SetGitHubToken(me, value, core.GitHubIdentity{Login: user.Login, UserID: user.ID})
				return gitHubDone{message: "Token sparad. På GitHub är du " + sanitize.Line(user.Login) + ".", err: err}
			})
		}
		if value == "" {
			err := c.ConnectGitHub(me, id, "")
			g.reload()
			g.message, g.good = "Projektet är inte längre kopplat till GitHub.", true
			if err != nil {
				g.message, g.good = gitHubError(err), false
			}
			return nil
		}
		name, err := core.CleanGitHubRepo(value)
		if err != nil {
			g.message, g.good = gitHubError(err), false
			return nil
		}
		if !g.hasKey {
			g.message, g.good = "Lägg in din token först, så att Kodbox kan kontrollera att arkivet finns.", false
			return nil
		}
		return g.run("Kontrollerar arkivet hos GitHub", func(ctx context.Context) gitHubDone {
			token, err := c.Secret(me, core.SecretGitHub)
			if err != nil {
				return gitHubDone{err: err}
			}
			found, err := client.Repo(ctx, token, name)
			if err != nil {
				return gitHubDone{err: err}
			}
			err = c.ConnectGitHub(me, id, found.FullName)
			return gitHubDone{message: "Projektet är kopplat till " + sanitize.Line(found.FullName) + ".", err: err}
		})
	}
	var cmd tea.Cmd
	g.input, cmd = g.input.Update(msg)
	return cmd
}

// sync hämtar från GitHub eller skickar dit, med den egna token. Med
// watch slås bevakningen på när allt som redan finns är hämtat, så att
// bara det som kommer sedan skrivs i kanalen.
func (g *gitHub) sync(fetch, watch bool) tea.Cmd {
	e, c, me, id := g.env, g.env.deps.Core, g.env.account.ID, g.id
	what := "Skickar till GitHub"
	if fetch {
		what = "Hämtar från GitHub"
	}
	return g.run(what, func(ctx context.Context) gitHubDone {
		// Behörigheten kontrolleras här, precis innan det händer.
		_, p, token, err := c.GitHubAccess(me, id, true)
		if err != nil {
			return gitHubDone{err: err}
		}
		who, _ := c.GitHubIdentityOf(me)
		remote := repo.Remote{URL: e.deps.GitHub.GitURL(p.GitHubRepo), Username: who.Login, Password: token}
		var result []repo.BranchSync
		if fetch {
			result, err = e.deps.Repos.Fetch(ctx, id, remote)
		} else {
			result, err = e.deps.Repos.Push(ctx, id, remote)
		}
		if fetch && !watch {
			// Före felet: även en hämtning som inte blev klar kan ha
			// fört med sig något nytt, och det sägs bara en gång.
			if newsErr := ghwatch.Announce(c, me, id, p.GitHubRepo, result); newsErr != nil && err == nil {
				err = newsErr
			}
		}
		if err != nil {
			return gitHubDone{err: err}
		}
		done := gitHubDone{message: "Klart."}
		if len(result) == 0 {
			done.message = "Det finns inga grenar att " + map[bool]string{true: "hämta", false: "skicka"}[fetch] + "."
		}
		for _, s := range result {
			done.lines = append(done.lines, syncLine(s, fetch))
			if s.State == repo.SyncNew || s.State == repo.SyncUpdated {
				c.RecordGitHub(me, id, fetch, s.Branch, s.Commits, s.Subject)
			}
		}
		if watch {
			if err := c.SetGitHubWatch(me, id, true); err != nil {
				return gitHubDone{err: err}
			}
			done.message = "Bevakningen är på. Nya commits på GitHub hämtas och skrivs i projektets kanal inom några minuter."
		}
		if fetch && e.deps.MaxProjectBytes > 0 {
			if size, _ := e.deps.Repos.Size(id); size > e.deps.MaxProjectBytes {
				done.lines = append(done.lines, styleError.Render("Projektet är nu större än serverns gräns. Be sysop om råd."))
			}
		}
		return done
	})
}

func syncLine(s repo.BranchSync, fetch bool) string {
	branch := styleAccent.Render(sanitize.Line(s.Branch))
	commits := fmt.Sprintf("%d commits", s.Commits)
	if s.Commits == 1 {
		commits = "1 commit"
	}
	switch s.State {
	case repo.SyncNew:
		return branch + "  ny gren, " + commits
	case repo.SyncUpdated:
		return branch + "  " + commits + styleDim.Render("  "+sanitize.Line(s.Subject))
	case repo.SyncAhead:
		if fetch {
			return branch + styleDim.Render("  har ändringar här som inte är skickade")
		}
		return branch + styleKey.Render("  GitHub har nyare ändringar, hämta först")
	case repo.SyncDiverged:
		return branch + styleError.Render("  har gått isär: slå ihop med git på din dator och skicka dit")
	}
	return branch + styleDim.Render("  redan lika")
}

// gitHubError gör ett fel till en mening för användaren.
func gitHubError(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "Avbrutet."
	case errors.Is(err, context.DeadlineExceeded):
		return "Det tog för lång tid och avbröts."
	case errors.Is(err, repo.ErrRemote):
		return "Det gick inte att nå arkivet hos GitHub."
	}
	return capitalizeFirst(sanitize.Line(err.Error())) + "."
}

func (g *gitHub) view() string {
	e := g.env
	if g.gone {
		return styleError.Render(wrap("GitHub går inte att använda här just nu.", e.width)) + "\n\n" + styleDim.Render("Tryck en tangent.")
	}
	var b strings.Builder
	token := styleDim.Render("ingen")
	if g.hasKey {
		token = "slutar på " + sanitize.Line(g.token.Hint)
		if g.who.Login != "" {
			token += styleDim.Render(" · ") + "du är " + styleBold.Render(sanitize.Line(g.who.Login))
		}
	}
	archive := styleDim.Render("inte kopplat")
	if g.p.GitHubRepo != "" {
		archive = styleAccent.Render(sanitize.Line(g.p.GitHubRepo))
	}
	b.WriteString(styleDim.Render("Din token: ") + token + "\n")
	b.WriteString(styleDim.Render("Arkiv:     ") + archive + "\n")
	if g.p.GitHubRepo != "" {
		watch := styleDim.Render("av")
		switch {
		case g.p.GitHubWatchProblem != "":
			watch = styleError.Render("fungerar inte: " + sanitize.Line(g.p.GitHubWatchProblem))
		case g.p.GitHubWatch:
			watch = styleGood.Render("på") + styleDim.Render(", med ägarens token")
		}
		b.WriteString(ansiTruncate(styleDim.Render("Bevakning: ")+watch, e.width) + "\n")
	}
	b.WriteString("\n")

	switch {
	case g.busy != "":
		b.WriteString(styleKey.Render(g.busy+" ...") + "\n")
		return b.String()
	case g.mode == gitHubToken:
		g.input.SetWidth(max(e.width-10, 5))
		b.WriteString(wrap("Skapa en finkornig token hos GitHub som bara gäller de arkiv du vill använda här, med rätt att läsa och skriva innehåll (Contents). Klistra in den här. Den visas aldrig igen och lagras krypterad.", e.width) + "\n\n")
		b.WriteString(styleDim.Render(wrap("Den som har root på servern kan i princip komma åt den.", e.width)) + "\n\n")
		b.WriteString(g.input.View())
		return b.String()
	case g.mode == gitHubRepo:
		g.input.SetWidth(max(e.width-4, 5))
		g.input.Prompt = "> "
		b.WriteString(wrap("Vilket arkiv på GitHub hör projektet till? Skriv ägare/namn. Lämna tomt för att koppla loss.", e.width) + "\n\n" + g.input.View())
		return b.String()
	case g.mode == gitHubForget:
		b.WriteString(styleKey.Render(wrap("Ta bort din token ur Kodbox? [J/N]", e.width)))
		return b.String()
	}

	item := func(key, label string) string {
		return styleDim.Render("[") + styleKey.Render(key) + styleDim.Render("] ") + label + "\n"
	}
	if g.hasKey {
		b.WriteString(item("T", "Byt token") + item("X", "Ta bort token"))
	} else {
		b.WriteString(item("T", "Lägg in token"))
	}
	if g.p.Role == core.ProjectOwner {
		b.WriteString(item("A", "Välj arkiv"))
		if g.p.GitHubWatch {
			b.WriteString(item("B", "Sluta bevaka"))
		} else if g.ready() {
			b.WriteString(item("B", "Bevaka: skriv nya commits i projektets kanal"))
		}
	}
	if g.ready() {
		if g.p.Role.CanWrite() {
			b.WriteString(item("H", "Hämta från GitHub") + item("S", "Skicka till GitHub"))
		}
		b.WriteString(item("P", "Pull requests") + item("I", "Ärenden"))
	}
	if g.message != "" {
		style := styleError
		if g.good {
			style = styleGood
		}
		b.WriteString("\n" + style.Render(wrap(g.message, e.width)) + "\n")
	}
	for _, line := range g.lines {
		b.WriteString(ansiTruncate(line, e.width) + "\n")
	}
	return b.String()
}
