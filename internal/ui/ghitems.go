package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/core"
	"kodbox/internal/github"
	"kodbox/internal/sanitize"
)

type itemsMode int

const (
	itemsList itemsMode = iota
	itemsDetail
	itemsDiff
	itemsAsk // frågar efter text, ett fält i taget
)

// itemsLoaded är svaret från GitHub på något som gjordes i bakgrunden.
type itemsLoaded struct {
	list     []github.Item
	item     *github.Item
	comments []github.Comment
	diff     *string
	base     string // arkivets huvudgren, när en pull request ska skapas
	message  string
	err      error
}

// gitHubItems visar projektets pull requests eller ärenden på GitHub,
// och låter medlemmen skapa nya och kommentera med sin egen token.
type gitHubItems struct {
	env   *env
	id    int64
	pulls bool
	p     core.Project
	gone  bool

	mode     itemsMode
	list     []github.Item
	selected int
	item     github.Item
	pager    pager

	// En fråga i taget: answers fylls på tills allt är besvarat.
	questions []string
	answers   []string
	submit    func(answers []string) tea.Cmd
	input     textinput.Model

	busy    string
	message string
	good    bool
	ctx     context.Context
	cancel  context.CancelFunc
}

func newGitHubItems(e *env, projectID int64, pulls bool) *gitHubItems {
	g := &gitHubItems{env: e, id: projectID, pulls: pulls}
	g.ctx, g.cancel = context.WithCancel(context.Background())
	return g
}

func (g *gitHubItems) init() tea.Cmd { return g.loadList() }
func (g *gitHubItems) close()        { g.cancel() }

func (g *gitHubItems) title() string {
	if g.pulls {
		return g.p.Name + " · Pull requests"
	}
	return g.p.Name + " · Ärenden"
}

func (g *gitHubItems) position() Position { return Position{Screen: "github", Project: g.id} }

func (g *gitHubItems) hints() string {
	switch {
	case g.busy != "":
		return hintLine(hint("Esc", "avbryt"))
	case g.mode == itemsAsk:
		return hintLine(hint("Enter", "fortsätt"), hint("Esc", "avbryt"))
	case g.mode == itemsDiff:
		return hintLine(hint("↑↓", "bläddra"), hint("Esc", "tillbaka"))
	case g.mode == itemsDetail && g.pulls:
		return hintLine(hint("↑↓", "bläddra"), hint("D", "ändringar"), hint("K", "kommentera"), hint("Esc", "lista"))
	case g.mode == itemsDetail:
		return hintLine(hint("↑↓", "bläddra"), hint("K", "kommentera"), hint("Esc", "lista"))
	}
	what := "nytt ärende"
	if g.pulls {
		what = "ny pull request"
	}
	return hintLine(hint("↑↓", "välj"), hint("Enter", "öppna"), hint("N", what), hint("Esc", "GitHub"))
}

func (g *gitHubItems) rows() int { return max(g.env.bodyHeight()-2, 1) }

// call gör ett anrop till GitHub med medlemmens egen token. Att
// medlemmen får det kontrolleras precis innan, varje gång.
func (g *gitHubItems) call(what string, write bool, work func(ctx context.Context, c *github.Client, token, repo string) itemsLoaded) tea.Cmd {
	g.busy, g.message = what, ""
	e, id, ctx := g.env, g.id, g.ctx
	return func() tea.Msg {
		_, p, token, err := e.deps.Core.GitHubAccess(e.account.ID, id, write)
		if err != nil {
			return itemsLoaded{err: err}
		}
		if e.deps.GitHub == nil {
			return itemsLoaded{err: core.ErrGitHubOff}
		}
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		return work(ctx, e.deps.GitHub, token, p.GitHubRepo)
	}
}

func (g *gitHubItems) loadList() tea.Cmd {
	pulls := g.pulls
	return g.call("Hämtar från GitHub", false, func(ctx context.Context, c *github.Client, token, repo string) itemsLoaded {
		var out itemsLoaded
		if pulls {
			out.list, out.err = c.Pulls(ctx, token, repo)
		} else {
			out.list, out.err = c.Issues(ctx, token, repo)
		}
		if out.list == nil {
			out.list = []github.Item{}
		}
		return out
	})
}

func (g *gitHubItems) loadItem(number int) tea.Cmd {
	pulls := g.pulls
	return g.call("Hämtar från GitHub", false, func(ctx context.Context, c *github.Client, token, repo string) itemsLoaded {
		var item github.Item
		var err error
		if pulls {
			item, err = c.Pull(ctx, token, repo, number)
		} else {
			item, err = c.Issue(ctx, token, repo, number)
		}
		if err != nil {
			return itemsLoaded{err: err}
		}
		comments, err := c.Comments(ctx, token, repo, number)
		if comments == nil {
			comments = []github.Comment{}
		}
		return itemsLoaded{item: &item, comments: comments, err: err}
	})
}

func (g *gitHubItems) ask(questions []string, submit func([]string) tea.Cmd) {
	g.mode, g.questions, g.answers, g.submit = itemsAsk, questions, nil, submit
	g.input = newInput("> ", 1000)
}

func (g *gitHubItems) update(msg tea.Msg) (screen, tea.Cmd) {
	id := g.id
	back := goTo(func(e *env) *gitHub { return newGitHub(e, id) })
	switch msg := msg.(type) {
	case itemsLoaded:
		g.busy = ""
		if p, err := g.env.deps.Core.Project(g.env.account.ID, g.id); err == nil {
			g.p = p
		}
		switch {
		case msg.err != nil:
			g.message, g.good = gitHubError(msg.err), false
			if g.list == nil && g.mode == itemsList {
				g.gone = true
			}
		case msg.base != "":
			g.askPull(msg.base)
		case msg.diff != nil:
			g.mode = itemsDiff
			g.pager = pager{lines: colorDiff(sanitize.Code(*msg.diff))}
		case msg.item != nil:
			g.mode, g.item = itemsDetail, *msg.item
			g.pager = pager{lines: g.detail(*msg.item, msg.comments)}
			g.message, g.good = msg.message, true
		case msg.list != nil:
			g.mode, g.list = itemsList, msg.list
			g.selected = min(g.selected, max(len(g.list)-1, 0))
			g.message, g.good = msg.message, true
		}
		return g, nil
	case tea.PasteMsg:
		if g.busy == "" && g.mode == itemsAsk {
			var cmd tea.Cmd
			g.input, cmd = g.input.Update(msg)
			return g, cmd
		}
	case tea.KeyPressMsg:
		key := msg.String()
		switch {
		case g.busy != "":
			if key == "esc" {
				g.cancel()
				g.ctx, g.cancel = context.WithCancel(context.Background())
			}
		case g.gone:
			return g, back
		case g.mode == itemsAsk:
			return g, g.updateAsk(msg)
		case g.mode == itemsDiff:
			if key == "esc" || key == "q" {
				return g, g.loadItem(g.item.Number)
			}
			g.pager.update(msg, g.rows())
		case g.mode == itemsDetail:
			number := g.item.Number
			switch strings.ToLower(key) {
			case "esc", "q":
				return g, g.loadList()
			case "d":
				if g.pulls {
					return g, g.call("Hämtar ändringarna", false, func(ctx context.Context, c *github.Client, token, repo string) itemsLoaded {
						diff, err := c.PullDiff(ctx, token, repo, number)
						return itemsLoaded{diff: &diff, err: err}
					})
				}
			case "k":
				g.ask([]string{"Din kommentar:"}, func(a []string) tea.Cmd {
					return g.call("Skickar kommentaren", false, func(ctx context.Context, c *github.Client, token, repo string) itemsLoaded {
						if err := c.AddComment(ctx, token, repo, number, a[0]); err != nil {
							return itemsLoaded{err: err}
						}
						out := g.reloadItem(ctx, c, token, repo, number)
						out.message = "Kommentaren är skickad."
						return out
					})
				})
			default:
				g.pager.update(msg, g.rows())
			}
		default:
			g.message = ""
			switch strings.ToLower(key) {
			case "esc", "q":
				return g, back
			case "up", "k":
				g.selected = max(g.selected-1, 0)
			case "down", "j":
				g.selected = min(g.selected+1, max(len(g.list)-1, 0))
			case "enter":
				if g.selected < len(g.list) {
					return g, g.loadItem(g.list[g.selected].Number)
				}
			case "n":
				return g, g.startNew()
			}
		}
	}
	return g, nil
}

// reloadItem läser om ett ärende med kommentarer, efter en ändring.
func (g *gitHubItems) reloadItem(ctx context.Context, c *github.Client, token, repo string, number int) itemsLoaded {
	var item github.Item
	var err error
	if g.pulls {
		item, err = c.Pull(ctx, token, repo, number)
	} else {
		item, err = c.Issue(ctx, token, repo, number)
	}
	if err != nil {
		return itemsLoaded{err: err}
	}
	comments, err := c.Comments(ctx, token, repo, number)
	if comments == nil {
		comments = []github.Comment{}
	}
	return itemsLoaded{item: &item, comments: comments, err: err}
}

func (g *gitHubItems) startNew() tea.Cmd {
	if !g.pulls {
		g.ask([]string{"Rubrik på ärendet:", "Beskrivning (får vara tom):"}, func(a []string) tea.Cmd {
			return g.call("Skapar ärendet", false, func(ctx context.Context, c *github.Client, token, repo string) itemsLoaded {
				item, err := c.CreateIssue(ctx, token, repo, a[0], a[1])
				if err != nil {
					return itemsLoaded{err: err}
				}
				out := g.reloadItem(ctx, c, token, repo, item.Number)
				out.message = fmt.Sprintf("Ärende #%d är skapat.", item.Number)
				return out
			})
		})
		return nil
	}
	// En pull request går mot arkivets huvudgren om inget annat sägs.
	return g.call("Frågar GitHub om arkivet", true, func(ctx context.Context, c *github.Client, token, repo string) itemsLoaded {
		found, err := c.Repo(ctx, token, repo)
		if err == nil && found.DefaultBranch == "" {
			found.DefaultBranch = "main"
		}
		return itemsLoaded{base: found.DefaultBranch, err: err}
	})
}

func (g *gitHubItems) askPull(base string) {
	g.ask([]string{
		"Från vilken gren? Den ska vara skickad till GitHub:",
		"Till vilken gren? (tomt = " + sanitize.Line(base) + ")",
		"Rubrik:",
		"Beskrivning (får vara tom):",
	}, func(a []string) tea.Cmd {
		if a[1] == "" {
			a[1] = base
		}
		return g.call("Skapar pull request", true, func(ctx context.Context, c *github.Client, token, repo string) itemsLoaded {
			item, err := c.CreatePull(ctx, token, repo, a[2], a[3], a[0], a[1])
			if err != nil {
				return itemsLoaded{err: err}
			}
			out := g.reloadItem(ctx, c, token, repo, item.Number)
			out.message = fmt.Sprintf("Pull request #%d är skapad.", item.Number)
			return out
		})
	})
}

func (g *gitHubItems) updateAsk(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		g.mode = itemsList
		if g.item.Number != 0 && len(g.questions) == 1 {
			g.mode = itemsDetail
		}
		return nil
	case "enter":
		answer := strings.TrimSpace(g.input.Value())
		// Bara frågor som säger att de får vara tomma får det.
		if answer == "" && !strings.Contains(g.questions[len(g.answers)], "tom") {
			return nil
		}
		g.answers = append(g.answers, answer)
		g.input.SetValue("")
		if len(g.answers) < len(g.questions) {
			return nil
		}
		g.mode = itemsList
		return g.submit(g.answers)
	}
	var cmd tea.Cmd
	g.input, cmd = g.input.Update(msg)
	return cmd
}

// detail gör ett ärende med kommentarer till rader. All text kommer
// från GitHub och rensas som annan text från främlingar.
func (g *gitHubItems) detail(item github.Item, comments []github.Comment) []string {
	width := max(g.env.width, 20)
	var lines []string
	add := func(text string) { lines = append(lines, strings.Split(text, "\n")...) }
	state := styleGood.Render("öppen")
	switch {
	case item.Merged:
		state = styleAccent.Render("sammanslagen")
	case item.State == "closed":
		state = styleError.Render("stängd")
	case item.Draft:
		state = styleDim.Render("utkast")
	}
	add(styleBold.Render(wrap(fmt.Sprintf("#%d %s", item.Number, sanitize.Line(item.Title)), width)))
	meta := state + styleDim.Render(" · "+sanitize.Line(item.User.Login)+" · "+item.Created.Local().Format("2006-01-02"))
	add(meta)
	if item.Head.Ref != "" {
		add(styleAccent.Render(sanitize.Line(item.Head.Ref) + " → " + sanitize.Line(item.Base.Ref)))
	}
	add("")
	body := strings.TrimSpace(sanitize.Code(item.Body))
	if body == "" {
		body = styleDim.Render("Ingen beskrivning.")
	}
	add(wrap(body, width))
	for _, c := range comments {
		add("")
		add(styleTitle.Render(sanitize.Line(c.User.Login)) + styleDim.Render("  "+c.Created.Local().Format("2006-01-02 15:04")))
		add(wrap(strings.TrimSpace(sanitize.Code(c.Body)), width))
	}
	return lines
}

func (g *gitHubItems) view() string {
	e := g.env
	note := ""
	if g.message != "" {
		style := styleError
		if g.good {
			style = styleGood
		}
		note = style.Render(wrap(g.message, e.width))
	}
	switch {
	case g.busy != "":
		return styleKey.Render(g.busy + " ...")
	case g.gone:
		return note + "\n\n" + styleDim.Render("Tryck en tangent.")
	case g.mode == itemsAsk:
		g.input.SetWidth(max(e.width-4, 5))
		var b strings.Builder
		for i, answer := range g.answers {
			b.WriteString(styleDim.Render(wrap(g.questions[i], e.width)) + "\n" + ansi.Truncate(sanitize.Line(answer), e.width, "…") + "\n")
		}
		return b.String() + wrap(g.questions[len(g.answers)], e.width) + "\n" + g.input.View()
	case g.mode == itemsDetail || g.mode == itemsDiff:
		rows := g.rows()
		if note != "" {
			rows = max(rows-2, 1)
			return g.pager.view(e.width, rows) + "\n\n" + note
		}
		return g.pager.view(e.width, rows)
	}
	var b strings.Builder
	if len(g.list) == 0 {
		b.WriteString(styleDim.Render("Här finns inga öppna just nu.") + "\n")
	}
	start, end := window(len(g.list), g.selected, max(g.rows()-2, 1))
	for i := start; i < end; i++ {
		item := g.list[i]
		line := fmt.Sprintf("#%d %s", item.Number, sanitize.Line(item.Title))
		tail := styleDim.Render("  " + sanitize.Line(item.User.Login))
		if i == g.selected {
			b.WriteString(styleKey.Render("› ") + ansi.Truncate(styleBold.Render(line)+tail, e.width-2, "…") + "\n")
		} else {
			b.WriteString("  " + ansi.Truncate(line+tail, e.width-2, "…") + "\n")
		}
	}
	if note != "" {
		b.WriteString("\n" + note)
	}
	return b.String()
}
