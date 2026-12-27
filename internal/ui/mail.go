package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/core"
	"kodbox/internal/mail"
	"kodbox/internal/sanitize"
)

type mailMode int

const (
	mailFolders mailMode = iota
	mailList
	mailRead
	mailAsk     // en fråga i taget: koppla brevlåda, sök, mottagare, ämne
	mailWrite   // skriver brevets text
	mailConfirm // ja eller nej
)

const mailPage = 50

// mailDone är svaret från e-postservern på något som gjordes i bakgrunden.
type mailDone struct {
	folders []mail.Folder
	list    []mail.Summary
	total   int
	message *mail.Message
	note    string
	then    mailMode
	reload  bool // läs om det som visas
	sent    bool // brevet som skrevs är skickat
	err     error
}

// mailbox är e-postklienten mot medlemmens egen brevlåda.
type mailbox struct {
	env      *env
	off      bool // e-post går inte att använda här
	settings core.MailSettings
	linked   bool

	mode     mailMode
	folders  []mail.Folder
	selected int
	folder   string
	list     []mail.Summary
	total    int
	skip     int
	query    string
	row      int
	open     mail.Message
	pager    pager

	questions []mailQuestion
	answers   []string
	submit    func([]string) tea.Cmd
	input     textinput.Model
	intro     string

	out     mail.Outgoing
	body    *textbox
	confirm string
	yes     func() tea.Cmd

	busy   string
	note   string
	good   bool
	ctx    context.Context
	cancel context.CancelFunc
}

type mailQuestion struct {
	text     string
	secret   bool
	optional bool
	preset   string
}

func newMail(e *env) *mailbox {
	m := &mailbox{env: e}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.refresh()
	return m
}

func (m *mailbox) refresh() {
	c, me := m.env.deps.Core, m.env.account.ID
	m.off = m.env.deps.Mail == nil || c.MailEnabled(me) != nil
	settings, err := c.MailSettingsOf(me)
	m.settings, m.linked = settings, err == nil
}

func (m *mailbox) init() tea.Cmd {
	if m.off || !m.linked {
		return nil
	}
	return m.loadFolders()
}

func (m *mailbox) close()             { m.cancel() }
func (m *mailbox) position() Position { return Position{Screen: "mail"} }

func (m *mailbox) title() string {
	switch {
	case m.mode == mailList || m.mode == mailRead:
		return "Post · " + sanitize.Line(m.folder)
	case m.mode == mailWrite:
		return "Post · Nytt brev"
	}
	return "Post"
}

func (m *mailbox) hints() string {
	narrow := m.env.narrow()
	switch {
	case m.busy != "":
		return hintLine(hint("Esc", "avbryt"))
	case m.mode == mailAsk:
		return hintLine(hint("Enter", "fortsätt"), hint("Esc", "avbryt"))
	case m.mode == mailConfirm:
		return hintLine(hint("J", "ja"), hint("N", "nej"))
	case m.mode == mailWrite:
		return hintLine(hint("Ctrl+S", "skicka"), hint("Esc", "avbryt"))
	case m.mode == mailRead && narrow:
		return hintLine(hint("S", "svara"), hint("D", "släng"), hint("Esc", "lista"))
	case m.mode == mailRead:
		return hintLine(hint("S", "svara"), hint("F", "flagga"), hint("U", "oläst"), hint("A", "arkivera"), hint("D", "papperskorg"), hint("Esc", "lista"))
	case m.mode == mailList && narrow:
		return hintLine(hint("Enter", "läs"), hint("N", "nytt"), hint("/", "sök"), hint("Esc", "mappar"))
	case m.mode == mailList:
		return hintLine(hint("↑↓", "välj"), hint("Enter", "läs"), hint("N", "nytt brev"), hint("/", "sök"), hint("PgDn", "äldre"), hint("Esc", "mappar"))
	case !m.linked:
		return hintLine(hint("K", "koppla brevlåda"), hint("Esc", "meny"))
	}
	return hintLine(hint("Enter", "öppna"), hint("N", "nytt brev"), hint("X", "koppla loss"), hint("Esc", "meny"))
}

func (m *mailbox) rows() int { return max(m.env.bodyHeight()-2, 1) }

func toAccount(s core.MailSettings) mail.Account {
	return mail.Account{Address: s.Address, Name: s.Name, Username: s.Username,
		IMAPHost: s.IMAPHost, IMAPPort: s.IMAPPort, SMTPHost: s.SMTPHost, SMTPPort: s.SMTPPort}
}

// call gör något mot medlemmens e-postserver. Att medlemmen får det
// kontrolleras precis innan, varje gång, och lösenordet hämtas då.
func (m *mailbox) call(what string, work func(ctx context.Context, c *mail.Client, a mail.Account, password string) mailDone) tea.Cmd {
	m.busy, m.note = what, ""
	e, ctx := m.env, m.ctx
	return func() tea.Msg {
		settings, password, err := e.deps.Core.MailAccess(e.account.ID)
		if err != nil {
			return mailDone{err: err}
		}
		if e.deps.Mail == nil {
			return mailDone{err: core.ErrMailOff}
		}
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		return work(ctx, e.deps.Mail, toAccount(settings), password)
	}
}

func (m *mailbox) loadFolders() tea.Cmd {
	return m.call("Hämtar mappar", func(ctx context.Context, c *mail.Client, a mail.Account, pw string) mailDone {
		folders, err := c.Folders(ctx, a, pw)
		if folders == nil {
			folders = []mail.Folder{}
		}
		return mailDone{folders: folders, then: mailFolders, err: err}
	})
}

func (m *mailbox) loadList() tea.Cmd {
	folder, skip, query := m.folder, m.skip, m.query
	return m.call("Hämtar brev", func(ctx context.Context, c *mail.Client, a mail.Account, pw string) mailDone {
		var done mailDone
		if query != "" {
			done.list, done.err = c.Search(ctx, a, pw, folder, query, mailPage)
			done.total = len(done.list)
		} else {
			done.list, done.total, done.err = c.List(ctx, a, pw, folder, skip, mailPage)
		}
		if done.list == nil {
			done.list = []mail.Summary{}
		}
		done.then = mailList
		return done
	})
}

func (m *mailbox) ask(intro string, questions []mailQuestion, submit func([]string) tea.Cmd) {
	m.mode, m.intro, m.questions, m.answers, m.submit = mailAsk, intro, questions, nil, submit
	m.nextQuestion()
}

func (m *mailbox) nextQuestion() {
	q := m.questions[len(m.answers)]
	m.input = newInput("> ", 300)
	if q.secret {
		m.input.EchoMode = textinput.EchoPassword
	}
	m.input.SetValue(q.preset)
	m.input.CursorEnd()
}

func (m *mailbox) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case mailDone:
		m.busy = ""
		m.refresh()
		if msg.err != nil {
			m.note, m.good = mailError(msg.err), false
			if m.mode == mailAsk || m.mode == mailConfirm {
				m.mode = mailFolders
			}
			return m, nil
		}
		if msg.note != "" {
			m.note, m.good = msg.note, true // ligger kvar medan listan läses om
		}
		if msg.sent {
			m.body = nil
		}
		switch {
		case msg.reload && m.folder != "":
			m.mode = mailList
			cmd := m.loadList()
			m.note, m.good = msg.note, true
			return m, cmd
		case msg.reload:
			cmd := m.loadFolders()
			m.note, m.good = msg.note, true
			return m, cmd
		case msg.message != nil:
			m.mode, m.open = mailRead, *msg.message
			m.pager = pager{lines: m.letter(*msg.message)}
		case msg.list != nil:
			m.mode, m.list, m.total = mailList, msg.list, msg.total
			m.row = min(m.row, max(len(m.list)-1, 0))
		case msg.folders != nil:
			m.mode, m.folders = mailFolders, msg.folders
			m.selected = min(m.selected, max(len(m.folders)-1, 0))
		}
		return m, nil
	case tea.PasteMsg:
		switch {
		case m.busy != "":
		case m.mode == mailAsk:
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
		case m.mode == mailWrite:
			m.body.insert(msg.Content)
		}
		return m, nil
	case tea.KeyPressMsg:
		key := msg.String()
		switch {
		case m.busy != "":
			if key == "esc" {
				m.cancel()
				m.ctx, m.cancel = context.WithCancel(context.Background())
			}
			return m, nil
		case m.off:
			return m, goTo(newMenu)
		case m.mode == mailAsk:
			return m, m.updateAsk(msg)
		case m.mode == mailConfirm:
			yes := m.yes
			m.mode, m.yes = mailFolders, nil
			if m.body != nil {
				m.mode = mailWrite
			} else if m.folder != "" {
				m.mode = mailList
			}
			if strings.ToLower(key) == "j" && yes != nil {
				return m, yes()
			}
			return m, nil
		case m.mode == mailWrite:
			return m, m.updateWrite(msg)
		case m.mode == mailRead:
			return m, m.updateRead(msg)
		case m.mode == mailList:
			return m, m.updateList(msg)
		}
		return m, m.updateFolders(msg)
	}
	return m, nil
}

func (m *mailbox) updateFolders(msg tea.KeyPressMsg) tea.Cmd {
	m.note = ""
	switch strings.ToLower(msg.String()) {
	case "esc", "q":
		return goTo(newMenu)
	case "k":
		if !m.linked {
			m.startSetup()
		}
	case "x":
		if m.linked {
			m.mode, m.confirm = mailConfirm, "Koppla loss brevlådan och ta bort applösenordet ur Kodbox?"
			m.yes = func() tea.Cmd {
				err := m.env.deps.Core.DeleteMail(m.env.account.ID)
				m.refresh()
				m.folders, m.folder = nil, ""
				m.note, m.good = "Brevlådan är bortkopplad. Ta också bort applösenordet hos din e-postleverantör.", true
				if err != nil {
					m.note, m.good = mailError(err), false
				}
				return nil
			}
		}
	case "up":
		m.selected = max(m.selected-1, 0)
	case "down":
		m.selected = min(m.selected+1, max(len(m.folders)-1, 0))
	case "n":
		if m.linked {
			m.compose(mail.Outgoing{}, "")
		}
	case "enter":
		if m.linked && m.selected < len(m.folders) {
			m.folder, m.skip, m.query, m.row = m.folders[m.selected].Name, 0, "", 0
			return m.loadList()
		}
	}
	return nil
}

func (m *mailbox) updateList(msg tea.KeyPressMsg) tea.Cmd {
	m.note = ""
	switch strings.ToLower(msg.String()) {
	case "esc", "q":
		if m.query != "" {
			m.query = ""
			return m.loadList()
		}
		m.folder = ""
		return m.loadFolders()
	case "up":
		m.row = max(m.row-1, 0)
	case "down":
		m.row = min(m.row+1, max(len(m.list)-1, 0))
	case "pgdown":
		if m.query == "" && m.skip+len(m.list) < m.total {
			m.skip, m.row = m.skip+mailPage, 0
			return m.loadList()
		}
	case "pgup":
		if m.skip > 0 {
			m.skip, m.row = max(m.skip-mailPage, 0), 0
			return m.loadList()
		}
	case "/":
		m.ask("", []mailQuestion{{text: "Sök i " + sanitize.Line(m.folder) + ":"}}, func(a []string) tea.Cmd {
			m.query, m.row = a[0], 0
			return m.loadList()
		})
	case "n":
		m.compose(mail.Outgoing{}, "")
	case "enter":
		if m.row < len(m.list) {
			folder, uid := m.folder, m.list[m.row].UID
			return m.call("Hämtar brevet", func(ctx context.Context, c *mail.Client, a mail.Account, pw string) mailDone {
				message, err := c.Read(ctx, a, pw, folder, uid)
				return mailDone{message: &message, err: err}
			})
		}
	}
	return nil
}

func (m *mailbox) updateRead(msg tea.KeyPressMsg) tea.Cmd {
	folder, uid, open := m.folder, m.open.UID, m.open
	change := func(what, note string, work func(ctx context.Context, c *mail.Client, a mail.Account, pw string) error) tea.Cmd {
		return m.call(what, func(ctx context.Context, c *mail.Client, a mail.Account, pw string) mailDone {
			return mailDone{note: note, reload: true, err: work(ctx, c, a, pw)}
		})
	}
	switch strings.ToLower(msg.String()) {
	case "esc", "q":
		m.mode = mailList
		return m.loadList()
	case "s":
		subject := open.Subject
		if !strings.HasPrefix(strings.ToLower(subject), "sv:") && !strings.HasPrefix(strings.ToLower(subject), "re:") {
			subject = "Sv: " + subject
		}
		quoted := "\n\n" + open.Date.Local().Format("2006-01-02 15:04") + " skrev " + open.From + ":\n"
		for _, line := range strings.Split(open.Text, "\n") {
			quoted += "> " + line + "\n"
		}
		m.compose(mail.Outgoing{To: []string{open.ReplyTo}, Subject: subject, InReplyTo: open.MessageID, References: open.References}, quoted)
	case "f":
		return change("Flaggar", map[bool]string{true: "Flaggan är borttagen.", false: "Brevet är flaggat."}[open.Flagged],
			func(ctx context.Context, c *mail.Client, a mail.Account, pw string) error {
				return c.SetFlag(ctx, a, pw, folder, uid, true, !open.Flagged)
			})
	case "u":
		return change("Märker som oläst", "Brevet är märkt som oläst.", func(ctx context.Context, c *mail.Client, a mail.Account, pw string) error {
			return c.SetFlag(ctx, a, pw, folder, uid, false, false)
		})
	case "a":
		return change("Arkiverar", "Brevet är arkiverat.", func(ctx context.Context, c *mail.Client, a mail.Account, pw string) error {
			return c.MoveTo(ctx, a, pw, folder, uid, "archive")
		})
	case "d":
		return change("Flyttar till papperskorgen", "Brevet ligger i papperskorgen.", func(ctx context.Context, c *mail.Client, a mail.Account, pw string) error {
			return c.MoveTo(ctx, a, pw, folder, uid, "trash")
		})
	default:
		m.pager.update(msg, m.rows())
	}
	return nil
}

// compose börjar ett nytt brev. Mottagare och ämne frågas först, sedan
// skrivs texten.
func (m *mailbox) compose(out mail.Outgoing, body string) {
	m.ask("", []mailQuestion{
		{text: "Till (flera skiljs med komma):", preset: strings.Join(out.To, ", ")},
		{text: "Ämne:", preset: out.Subject, optional: true},
	}, func(a []string) tea.Cmd {
		to, err := mail.ParseRecipients(a[0])
		if err != nil || len(to) == 0 {
			m.note, m.good = "Det gick inte att tolka mottagarna.", false
			return nil
		}
		out.To, out.Subject = to, a[1]
		m.out, m.body, m.mode = out, newTextbox(body), mailWrite
		return nil
	})
}

func (m *mailbox) updateWrite(msg tea.KeyPressMsg) tea.Cmd {
	m.note = ""
	switch msg.String() {
	case "esc":
		m.mode, m.confirm = mailConfirm, "Slänga brevet?"
		m.yes = func() tea.Cmd {
			m.body, m.mode = nil, mailFolders
			if m.folder != "" {
				m.mode = mailList
			}
			return nil
		}
	case "ctrl+s":
		if strings.TrimSpace(m.body.text()) == "" {
			m.note, m.good = "Brevet är tomt.", false
			return nil
		}
		m.mode, m.confirm = mailConfirm, "Skicka brevet till "+sanitize.Line(strings.Join(m.out.To, ", "))+"?"
		m.yes = func() tea.Cmd {
			out := m.out
			out.Text = m.body.text()
			return m.call("Skickar", func(ctx context.Context, c *mail.Client, a mail.Account, pw string) mailDone {
				if err := c.Send(ctx, a, pw, out); err != nil {
					return mailDone{err: err}
				}
				return mailDone{note: "Brevet är skickat.", reload: true, sent: true}
			})
		}
	default:
		m.body.update(msg, m.rows()-3)
	}
	return nil
}

func (m *mailbox) updateAsk(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.input.SetValue("")
		m.mode = mailFolders
		if m.folder != "" {
			m.mode = mailList
		}
		return nil
	case "enter":
		q := m.questions[len(m.answers)]
		answer := strings.TrimSpace(m.input.Value())
		m.input.SetValue("")
		if answer == "" && !q.optional {
			m.nextQuestion()
			return nil
		}
		m.answers = append(m.answers, answer)
		if len(m.answers) < len(m.questions) {
			m.nextQuestion()
			return nil
		}
		answers, submit := m.answers, m.submit
		m.answers = nil
		m.mode = mailFolders
		if m.folder != "" {
			m.mode = mailList
		}
		return submit(answers)
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd
}

// startSetup kopplar en brevlåda: adressen först, sedan det som behövs.
func (m *mailbox) startSetup() {
	m.ask("Kodbox läser och skickar e-post mot din egen brevlåda. Inga brev lagras här.", []mailQuestion{{text: "Din e-postadress:"}}, func(a []string) tea.Cmd {
		account, note, known, refuse := mail.Guess(a[0])
		if refuse != "" {
			m.note, m.good = refuse, false
			return nil
		}
		warning := "Använd ett applösenord, aldrig ditt vanliga lösenord. Det lagras krypterat, men den som har root på servern kan i princip komma åt det, och med tillgång till din e-post går det att återställa lösenord på andra tjänster."
		questions := []mailQuestion{{text: "Applösenord:", secret: true}}
		if !known {
			note = "Kodbox känner inte till din leverantör. Fyll i uppgifterna från deras hjälpsidor."
			questions = append([]mailQuestion{
				{text: "IMAP-server (port 993):"},
				{text: "SMTP-server:"},
				{text: "SMTP-port, 465 eller 587:", preset: "465"},
				{text: "Användarnamn:", preset: account.Address},
			}, questions...)
		}
		m.ask(note+"\n\n"+warning, questions, func(a []string) tea.Cmd {
			password := a[len(a)-1]
			if !known {
				account.IMAPHost, account.SMTPHost, account.Username = a[0], a[1], a[3]
				fmt.Sscanf(a[2], "%d", &account.SMTPPort)
			}
			account.Name = m.env.account.Name
			if err := account.Validate(); err != nil {
				m.note, m.good = mailError(err), false
				return nil
			}
			e := m.env
			m.busy = "Provar att logga in"
			ctx := m.ctx
			return func() tea.Msg {
				if err := e.deps.Core.MailEnabled(e.account.ID); err != nil {
					return mailDone{err: err}
				}
				ctx, cancel := context.WithTimeout(ctx, time.Minute)
				defer cancel()
				if err := e.deps.Mail.Check(ctx, account, strings.ReplaceAll(password, " ", "")); err != nil {
					return mailDone{err: err}
				}
				err := e.deps.Core.SetMail(e.account.ID, core.MailSettings{Address: account.Address, Name: account.Name, Username: account.Username,
					IMAPHost: account.IMAPHost, IMAPPort: account.IMAPPort, SMTPHost: account.SMTPHost, SMTPPort: account.SMTPPort}, password)
				return mailDone{note: "Brevlådan är kopplad.", reload: true, err: err}
			}
		})
		return nil
	})
}

func mailError(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "Avbrutet."
	case errors.Is(err, context.DeadlineExceeded):
		return "Det tog för lång tid och avbröts."
	}
	text := capitalizeFirst(sanitize.Line(err.Error()))
	if !strings.HasSuffix(text, ".") {
		text += "."
	}
	return text
}

// letter gör ett brev till rader. Allt i det kommer från främlingar
// och rensas från styrkoder.
func (m *mailbox) letter(msg mail.Message) []string {
	width := max(m.env.width, 20)
	var lines []string
	add := func(text string) { lines = append(lines, strings.Split(text, "\n")...) }
	field := func(label, value string) {
		if value != "" {
			add(wrap(styleDim.Render(label)+sanitize.Line(value), width))
		}
	}
	add(styleBold.Render(wrap(sanitize.Line(msg.Subject), width)))
	from := msg.From
	if msg.Address != "" && msg.Address != msg.From {
		from += " <" + msg.Address + ">"
	}
	field("Från:  ", from)
	field("Till:  ", strings.Join(msg.To, ", "))
	field("Kopia: ", strings.Join(msg.Cc, ", "))
	field("Datum: ", msg.Date.Local().Format("2006-01-02 15:04"))
	for _, a := range msg.Attachments {
		field("Bilaga: ", fmt.Sprintf("%s (%d kB, visas inte här)", a.Name, (a.Size+1023)/1024))
	}
	if msg.FromHTML {
		add(styleDim.Render(wrap("Brevet är i HTML och visas som text. Bilder hämtas aldrig.", width)))
	}
	if msg.Truncated {
		add(styleDim.Render(wrap("Brevet är stort. Bara början visas.", width)))
	}
	add("")
	text := sanitize.Code(msg.Text)
	if strings.TrimSpace(text) == "" {
		text = styleDim.Render("Brevet har ingen text.")
	}
	add(wrap(text, width))
	return lines
}

func (m *mailbox) noteView() string {
	if m.note == "" {
		return ""
	}
	style := styleError
	if m.good {
		style = styleGood
	}
	return style.Render(wrap(m.note, m.env.width))
}

func (m *mailbox) view() string {
	e := m.env
	switch {
	case m.off:
		return styleError.Render(wrap("E-post går inte att använda här just nu.", e.width)) + "\n\n" + styleDim.Render("Tryck en tangent.")
	case m.busy != "":
		return styleKey.Render(m.busy + " ...")
	case m.mode == mailAsk:
		m.input.SetWidth(max(e.width-4, 5))
		var b strings.Builder
		if m.intro != "" {
			b.WriteString(styleDim.Render(wrap(m.intro, e.width)) + "\n\n")
		}
		for i, answer := range m.answers {
			if m.questions[i].secret {
				answer = "••••"
			}
			b.WriteString(styleDim.Render(m.questions[i].text+" ") + ansi.Truncate(sanitize.Line(answer), max(e.width-len(m.questions[i].text)-1, 5), "…") + "\n")
		}
		return b.String() + wrap(m.questions[len(m.answers)].text, e.width) + "\n" + m.input.View()
	case m.mode == mailConfirm:
		return styleKey.Render(wrap(m.confirm+" [J/N]", e.width))
	case m.mode == mailWrite:
		head := styleDim.Render("Till: ") + ansi.Truncate(sanitize.Line(strings.Join(m.out.To, ", ")), max(e.width-6, 5), "…") + "\n" +
			styleDim.Render("Ämne: ") + ansi.Truncate(sanitize.Line(m.out.Subject), max(e.width-6, 5), "…") + "\n" +
			styleDim.Render(strings.Repeat("─", e.width)) + "\n"
		out := head + m.body.view(e.width, max(m.rows()-3, 1))
		if note := m.noteView(); note != "" {
			out += "\n" + note
		}
		return out
	case m.mode == mailRead:
		if note := m.noteView(); note != "" {
			return m.pager.view(e.width, max(m.rows()-2, 1)) + "\n\n" + note
		}
		return m.pager.view(e.width, m.rows())
	case m.mode == mailList:
		var b strings.Builder
		head := fmt.Sprintf("%d brev", m.total)
		if m.query != "" {
			head = fmt.Sprintf("%d träffar på \"%s\"", len(m.list), sanitize.Line(m.query))
		} else if m.skip > 0 {
			head += fmt.Sprintf(", visar från nummer %d", m.skip+1)
		}
		b.WriteString(styleDim.Render(ansi.Truncate(head, e.width, "…")) + "\n")
		if len(m.list) == 0 {
			b.WriteString(styleDim.Render("Inga brev här.") + "\n")
		}
		rows := max(m.rows()-3, 1)
		start, end := window(len(m.list), m.row, rows)
		for i := start; i < end; i++ {
			s := m.list[i]
			mark := "  "
			switch {
			case s.Flagged:
				mark = styleKey.Render("★ ")
			case !s.Seen:
				mark = styleAccent.Render("● ")
			}
			who := ansi.Truncate(sanitize.Line(s.From), 16, "…")
			who += strings.Repeat(" ", max(17-ansi.StringWidth(who), 1))
			line := who + sanitize.Line(s.Subject)
			day := s.Date.Local()
			date := fmt.Sprintf("%2d %s", day.Day(), months[day.Month()-1])
			line = ansi.Truncate(line, max(e.width-12, 10), "…")
			line += strings.Repeat(" ", max(e.width-11-ansi.StringWidth(line), 1)) + styleDim.Render(date)
			if e.narrow() {
				line = ansi.Truncate(who+sanitize.Line(s.Subject), e.width-4, "…")
			}
			switch {
			case i == m.row:
				b.WriteString(styleKey.Render("›") + mark + styleBold.Render(line) + "\n")
			case !s.Seen:
				b.WriteString(" " + mark + styleBold.Render(line) + "\n")
			default:
				b.WriteString(" " + mark + line + "\n")
			}
		}
		return b.String() + "\n" + m.noteView()
	}
	var b strings.Builder
	if !m.linked {
		b.WriteString(wrap("Här kan du läsa och skriva e-post från din egen brevlåda. Ingen brevlåda är kopplad än.", e.width) + "\n\n")
		b.WriteString(styleDim.Render("[") + styleKey.Render("K") + styleDim.Render("] ") + "Koppla brevlåda\n\n")
		return b.String() + m.noteView()
	}
	b.WriteString(styleDim.Render("Brevlåda: ") + sanitize.Line(m.settings.Address) + "\n\n")
	start, end := window(len(m.folders), m.selected, max(m.rows()-4, 1))
	for i := start; i < end; i++ {
		f := m.folders[i]
		name := sanitize.Line(f.Name)
		if f.Role == "inbox" {
			name = "Inkorgen"
		}
		count := styleDim.Render(fmt.Sprintf("  %d", f.Total))
		if f.Unread > 0 {
			count = styleAccent.Render(fmt.Sprintf("  %d olästa", f.Unread)) + styleDim.Render(fmt.Sprintf(" av %d", f.Total))
		}
		if i == m.selected {
			b.WriteString(styleKey.Render("› ") + styleBold.Render(name) + count + "\n")
		} else {
			b.WriteString("  " + name + count + "\n")
		}
	}
	return b.String() + "\n" + m.noteView()
}
