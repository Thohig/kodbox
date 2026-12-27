// Package mail läser och skickar e-post åt en medlem, mot medlemmens
// egen brevlåda över IMAP och SMTP. Inget sparas här: varje anrop
// loggar in, gör sin sak och loggar ut. Lösenordet kommer in som
// argument och lämnar bara processen till medlemmens e-postserver.
package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // äldre teckenkodningar
	gomail "github.com/emersion/go-message/mail"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

// Account är var en medlems brevlåda finns. Lösenordet hör inte hit.
type Account struct {
	Address  string // avsändaradressen
	Name     string // namnet som står som avsändare
	Username string // inloggningsnamn, oftast adressen
	IMAPHost string
	IMAPPort int
	SMTPHost string
	SMTPPort int // 465 = TLS direkt, 587 = STARTTLS
}

var (
	ErrLogin    = errors.New("e-postservern godtar inte inloggningen. Kontrollera adressen och applösenordet")
	ErrServer   = errors.New("det gick inte att nå e-postservern")
	ErrAddress  = errors.New("det där ser inte ut som en e-postadress")
	ErrHost     = errors.New("servernamnet går inte att använda")
	ErrPort     = errors.New("porten ska vara 993 för IMAP och 465 eller 587 för SMTP")
	ErrNoFolder = errors.New("mappen finns inte")
	ErrNoMail   = errors.New("brevet finns inte längre")
	ErrRefused  = errors.New("e-postservern tog inte emot brevet")
)

// Validate kontrollerar uppgifterna innan något ansluts. Portarna är
// låsta till e-postens egna, så att Kodbox inte kan användas för att
// ansluta till vad som helst.
func (a Account) Validate() error {
	if _, err := gomail.ParseAddress(a.Address); err != nil || strings.ContainsAny(a.Address, " <>\r\n") {
		return ErrAddress
	}
	for _, host := range []string{a.IMAPHost, a.SMTPHost} {
		if !validHost(host) {
			return ErrHost
		}
	}
	if a.IMAPPort != 993 || (a.SMTPPort != 465 && a.SMTPPort != 587) {
		return ErrPort
	}
	if a.Username == "" || strings.ContainsAny(a.Username, "\r\n") {
		return ErrLogin
	}
	return nil
}

func validHost(host string) bool {
	if host == "" || len(host) > 253 || strings.HasPrefix(host, ".") || strings.HasPrefix(host, "-") {
		return false
	}
	for _, r := range host {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-') {
			return false
		}
	}
	return true
}

// Client ansluter till e-postservrar.
type Client struct {
	TLS        *tls.Config // nil = systemets certifikat
	AllowLocal bool        // tillåt adresser på den egna maskinen och det egna nätet (tester)
	Ports      map[int]int // skriver om portar (tester)
}

func (c *Client) dialer() *net.Dialer {
	return &net.Dialer{Timeout: 15 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		// Kontrollen görs på adressen som faktiskt ansluts, efter
		// namnuppslagningen, så att ett namn inte kan peka inåt.
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return ErrHost
		}
		ip := ap.Addr().Unmap()
		if !c.AllowLocal && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast()) {
			return ErrHost
		}
		return nil
	}}
}

func (c *Client) addr(host string, port int) string {
	if to, ok := c.Ports[port]; ok {
		port = to
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func (c *Client) tls(host string) *tls.Config {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if c.TLS != nil {
		cfg = c.TLS.Clone()
	}
	cfg.ServerName = host
	return cfg
}

// imap loggar in, kör fn och loggar ut.
func (c *Client) imap(ctx context.Context, a Account, password string, fn func(*imapclient.Client) error) error {
	if err := a.Validate(); err != nil {
		return err
	}
	client, err := imapclient.DialTLS(c.addr(a.IMAPHost, a.IMAPPort), &imapclient.Options{TLSConfig: c.tls(a.IMAPHost), Dialer: c.dialer()})
	if err != nil {
		if errors.Is(err, ErrHost) {
			return ErrHost
		}
		return ErrServer
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	if err := client.Login(a.Username, password).Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrLogin
	}
	err = fn(client)
	client.Logout().Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// Check provar att logga in.
func (c *Client) Check(ctx context.Context, a Account, password string) error {
	return c.imap(ctx, a, password, func(*imapclient.Client) error { return nil })
}

// Folder är en mapp i brevlådan.
type Folder struct {
	Name   string
	Total  int
	Unread int
	Role   string // inbox, sent, drafts, trash, archive, junk eller tom
}

func role(d *imap.ListData) string {
	if strings.EqualFold(d.Mailbox, "INBOX") {
		return "inbox"
	}
	for _, attr := range d.Attrs {
		switch attr {
		case imap.MailboxAttrSent:
			return "sent"
		case imap.MailboxAttrDrafts:
			return "drafts"
		case imap.MailboxAttrTrash:
			return "trash"
		case imap.MailboxAttrArchive, imap.MailboxAttrAll:
			return "archive"
		case imap.MailboxAttrJunk:
			return "junk"
		}
	}
	// Alla servrar märker inte ut sina mappar. Då får namnet avgöra.
	name := strings.ToLower(d.Mailbox)
	if d.Delim != 0 {
		if i := strings.LastIndex(name, string(d.Delim)); i >= 0 {
			name = name[i+1:]
		}
	}
	switch name {
	case "sent", "sent messages", "sent mail", "sent items", "skickat", "skickade":
		return "sent"
	case "drafts", "utkast":
		return "drafts"
	case "trash", "deleted messages", "deleted items", "papperskorg", "papperskorgen", "borttaget":
		return "trash"
	case "archive", "all mail", "arkiv":
		return "archive"
	case "junk", "spam", "skräppost":
		return "junk"
	}
	return ""
}

const maxFolders = 60

func folders(client *imapclient.Client, status bool) ([]Folder, error) {
	list, err := client.List("", "*", nil).Collect()
	if err != nil {
		return nil, ErrServer
	}
	var out []Folder
	for _, d := range list {
		selectable := true
		for _, attr := range d.Attrs {
			if attr == imap.MailboxAttrNoSelect || attr == imap.MailboxAttrNonExistent {
				selectable = false
			}
		}
		if !selectable || len(out) >= maxFolders {
			continue
		}
		f := Folder{Name: d.Mailbox, Role: role(d)}
		if status {
			if s, err := client.Status(d.Mailbox, &imap.StatusOptions{NumMessages: true, NumUnseen: true}).Wait(); err == nil {
				if s.NumMessages != nil {
					f.Total = int(*s.NumMessages)
				}
				if s.NumUnseen != nil {
					f.Unread = int(*s.NumUnseen)
				}
			}
		}
		out = append(out, f)
	}
	order := map[string]int{"inbox": 0, "": 1, "drafts": 2, "sent": 3, "archive": 4, "junk": 5, "trash": 6}
	sort.SliceStable(out, func(i, j int) bool {
		if order[out[i].Role] != order[out[j].Role] {
			return order[out[i].Role] < order[out[j].Role]
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// Folders listar mapparna med antal brev och olästa.
func (c *Client) Folders(ctx context.Context, a Account, password string) (list []Folder, err error) {
	err = c.imap(ctx, a, password, func(client *imapclient.Client) error {
		list, err = folders(client, true)
		return err
	})
	return list, err
}

// Summary är en rad i brevlistan.
type Summary struct {
	UID     uint32
	From    string // namn, eller adress om namn saknas
	Address string
	Subject string
	Date    time.Time
	Seen    bool
	Flagged bool
	Size    int64
}

func summary(m *imapclient.FetchMessageBuffer) Summary {
	s := Summary{UID: uint32(m.UID), Date: m.InternalDate, Size: m.RFC822Size}
	if e := m.Envelope; e != nil {
		s.Subject = e.Subject
		if !e.Date.IsZero() {
			s.Date = e.Date
		}
		if len(e.From) > 0 {
			s.Address = e.From[0].Addr()
			if s.From = e.From[0].Name; s.From == "" {
				s.From = s.Address
			}
		}
	}
	for _, flag := range m.Flags {
		switch flag {
		case imap.FlagSeen:
			s.Seen = true
		case imap.FlagFlagged:
			s.Flagged = true
		}
	}
	return s
}

var listItems = &imap.FetchOptions{Envelope: true, Flags: true, InternalDate: true, RFC822Size: true, UID: true}

func selectFolder(client *imapclient.Client, folder string, readOnly bool) (*imap.SelectData, error) {
	data, err := client.Select(folder, &imap.SelectOptions{ReadOnly: readOnly}).Wait()
	if err != nil {
		return nil, ErrNoFolder
	}
	return data, nil
}

// List ger breven i en mapp, nyast först. skip hoppar över de nyaste,
// för att bläddra bakåt. total är antalet brev i mappen.
func (c *Client) List(ctx context.Context, a Account, password, folder string, skip, limit int) (list []Summary, total int, err error) {
	err = c.imap(ctx, a, password, func(client *imapclient.Client) error {
		data, err := selectFolder(client, folder, true)
		if err != nil {
			return err
		}
		total = int(data.NumMessages)
		last := total - skip
		if last < 1 {
			return nil
		}
		var set imap.SeqSet
		set.AddRange(uint32(max(last-limit+1, 1)), uint32(last))
		messages, err := client.Fetch(set, listItems).Collect()
		if err != nil {
			return ErrServer
		}
		for i := len(messages) - 1; i >= 0; i-- {
			list = append(list, summary(messages[i]))
		}
		return nil
	})
	return list, total, err
}

// Search letar i en mapp efter brev som innehåller texten, nyast först.
func (c *Client) Search(ctx context.Context, a Account, password, folder, query string, limit int) (list []Summary, err error) {
	err = c.imap(ctx, a, password, func(client *imapclient.Client) error {
		if _, err := selectFolder(client, folder, true); err != nil {
			return err
		}
		found, err := client.UIDSearch(&imap.SearchCriteria{Text: []string{query}}, nil).Wait()
		if err != nil {
			return ErrServer
		}
		uids := found.AllUIDs()
		if len(uids) == 0 {
			return nil
		}
		if len(uids) > limit {
			uids = uids[len(uids)-limit:]
		}
		messages, err := client.Fetch(imap.UIDSetNum(uids...), listItems).Collect()
		if err != nil {
			return ErrServer
		}
		for _, m := range messages {
			list = append(list, summary(m))
		}
		sort.Slice(list, func(i, j int) bool { return list[i].UID > list[j].UID })
		return nil
	})
	return list, err
}

// Attachment är en bilaga. Innehållet hämtas aldrig hit.
type Attachment struct {
	Name string
	Size int
}

// Message är ett helt brev, så som det visas.
type Message struct {
	Summary
	To, Cc      []string
	ReplyTo     string // adressen ett svar ska gå till
	Text        string
	FromHTML    bool // texten är gjord av ett HTML-brev
	Attachments []Attachment
	MessageID   string
	References  []string
	Truncated   bool // brevet var större än det som hämtades
}

const (
	maxFetch = 2 << 20 // så mycket av ett brev hämtas
	maxText  = 256 << 10
)

// Read hämtar ett brev och märker det som läst.
func (c *Client) Read(ctx context.Context, a Account, password, folder string, uid uint32) (msg Message, err error) {
	err = c.imap(ctx, a, password, func(client *imapclient.Client) error {
		if _, err := selectFolder(client, folder, false); err != nil {
			return err
		}
		section := &imap.FetchItemBodySection{Partial: &imap.SectionPartial{Offset: 0, Size: maxFetch}}
		options := *listItems
		options.BodySection = []*imap.FetchItemBodySection{section}
		messages, err := client.Fetch(imap.UIDSetNum(imap.UID(uid)), &options).Collect()
		if err != nil {
			return ErrServer
		}
		if len(messages) == 0 {
			return ErrNoMail
		}
		m := messages[0]
		msg.Summary = summary(m)
		msg.Seen = true
		raw := m.FindBodySection(section)
		if raw == nil && len(m.BodySection) > 0 {
			raw = m.BodySection[0].Bytes
		}
		msg.Truncated = m.RFC822Size > int64(len(raw))
		parse(raw, &msg)
		return nil
	})
	return msg, err
}

func addresses(list []*gomail.Address) []string {
	var out []string
	for _, a := range list {
		if a.Name != "" {
			out = append(out, a.Name+" <"+a.Address+">")
		} else {
			out = append(out, a.Address)
		}
	}
	return out
}

// parse plockar ut det som ska visas ur brevets råa text. Ett trasigt
// eller avkortat brev ger så mycket som gick att läsa.
func parse(raw []byte, msg *Message) {
	reader, err := gomail.CreateReader(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) || reader == nil {
		msg.Text = "Brevet gick inte att tolka."
		return
	}
	h := reader.Header
	to, _ := h.AddressList("To")
	cc, _ := h.AddressList("Cc")
	msg.To, msg.Cc = addresses(to), addresses(cc)
	msg.MessageID, _ = h.MessageID()
	msg.References, _ = h.MsgIDList("References")
	if reply, _ := h.AddressList("Reply-To"); len(reply) > 0 {
		msg.ReplyTo = reply[0].Address
	} else {
		msg.ReplyTo = msg.Address
	}
	var plain, rich string
	for {
		part, err := reader.NextPart()
		if err != nil && !message.IsUnknownCharset(err) {
			break
		}
		switch ph := part.Header.(type) {
		case *gomail.InlineHeader:
			kind, _, _ := ph.ContentType()
			body, _ := io.ReadAll(io.LimitReader(part.Body, maxText))
			switch {
			case kind == "text/plain" && plain == "":
				plain = string(body)
			case kind == "text/html" && rich == "":
				rich = string(body)
			}
		case *gomail.AttachmentHeader:
			name, _ := ph.Filename()
			if name == "" {
				name = "namnlös bilaga"
			}
			n, _ := io.Copy(io.Discard, part.Body)
			msg.Attachments = append(msg.Attachments, Attachment{Name: name, Size: int(n)})
		}
	}
	switch {
	case strings.TrimSpace(plain) != "":
		msg.Text = tidy(plain, false)
	case rich != "":
		msg.Text, msg.FromHTML = htmlToText(rich), true
	}
}

// SetFlag märker eller avmärker ett brev som läst eller flaggat.
func (c *Client) SetFlag(ctx context.Context, a Account, password, folder string, uid uint32, flagged, on bool) error {
	return c.imap(ctx, a, password, func(client *imapclient.Client) error {
		if _, err := selectFolder(client, folder, false); err != nil {
			return err
		}
		store := &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}
		if flagged {
			store.Flags = []imap.Flag{imap.FlagFlagged}
		}
		if !on {
			store.Op = imap.StoreFlagsDel
		}
		if err := client.Store(imap.UIDSetNum(imap.UID(uid)), store, nil).Close(); err != nil {
			return ErrServer
		}
		return nil
	})
}

// MoveTo flyttar ett brev till mappen med rollen "trash" eller
// "archive". Inget tas bort för gott: det sköter e-postservern.
func (c *Client) MoveTo(ctx context.Context, a Account, password, folder string, uid uint32, role string) error {
	return c.imap(ctx, a, password, func(client *imapclient.Client) error {
		list, err := folders(client, false)
		if err != nil {
			return err
		}
		target := ""
		for _, f := range list {
			if f.Role == role {
				target = f.Name
			}
		}
		if target == "" || target == folder {
			return ErrNoFolder
		}
		if _, err := selectFolder(client, folder, false); err != nil {
			return err
		}
		if _, err := client.Move(imap.UIDSetNum(imap.UID(uid)), target).Wait(); err != nil {
			return ErrServer
		}
		return nil
	})
}

// Outgoing är ett brev som ska skickas.
type Outgoing struct {
	To, Cc     []string
	Subject    string
	Text       string
	InReplyTo  string
	References []string
}

// ParseRecipients tolkar en rad med adresser skilda med komma.
func ParseRecipients(line string) ([]string, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil, nil
	}
	list, err := gomail.ParseAddressList(line)
	if err != nil {
		return nil, ErrAddress
	}
	var out []string
	for _, a := range list {
		if !strings.Contains(a.Address, "@") || strings.ContainsAny(a.Address, " \r\n<>") {
			return nil, ErrAddress
		}
		out = append(out, a.Address)
	}
	return out, nil
}

// Send skickar ett brev genom medlemmens egen e-postserver.
func (c *Client) Send(ctx context.Context, a Account, password string, out Outgoing) error {
	if err := a.Validate(); err != nil {
		return err
	}
	if len(out.To) == 0 {
		return ErrAddress
	}
	var h gomail.Header
	h.SetDate(time.Now())
	h.SetSubject(strings.Join(strings.Fields(out.Subject), " "))
	h.SetAddressList("From", []*gomail.Address{{Name: a.Name, Address: a.Address}})
	toList := func(list []string) (addrs []*gomail.Address) {
		for _, address := range list {
			addrs = append(addrs, &gomail.Address{Address: address})
		}
		return addrs
	}
	h.SetAddressList("To", toList(out.To))
	if len(out.Cc) > 0 {
		h.SetAddressList("Cc", toList(out.Cc))
	}
	if _, domain, ok := strings.Cut(a.Address, "@"); ok {
		h.GenerateMessageIDWithHostname(domain)
	}
	if out.InReplyTo != "" {
		h.SetMsgIDList("In-Reply-To", []string{out.InReplyTo})
		h.SetMsgIDList("References", append(append([]string{}, out.References...), out.InReplyTo))
	}
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Transfer-Encoding", "quoted-printable")
	var buf bytes.Buffer
	w, err := gomail.CreateSingleInlineWriter(&buf, h)
	if err != nil {
		return err
	}
	io.WriteString(w, strings.ReplaceAll(strings.ReplaceAll(out.Text, "\r\n", "\n"), "\n", "\r\n"))
	if err := w.Close(); err != nil {
		return err
	}

	conn, err := c.dialer().DialContext(ctx, "tcp", c.addr(a.SMTPHost, a.SMTPPort))
	if err != nil {
		if errors.Is(err, ErrHost) {
			return ErrHost
		}
		return ErrServer
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(time.Minute))
	var client *smtp.Client
	if a.SMTPPort == 465 {
		secure := tls.Client(conn, c.tls(a.SMTPHost))
		if err := secure.HandshakeContext(ctx); err != nil {
			conn.Close()
			return ErrServer
		}
		client = smtp.NewClient(secure)
	} else if client, err = smtp.NewClientStartTLS(conn, c.tls(a.SMTPHost)); err != nil {
		conn.Close()
		return ErrServer // utan kryptering skickas inget
	}
	defer client.Close()
	if err := client.Auth(sasl.NewPlainClient("", a.Username, password)); err != nil {
		return ErrLogin
	}
	if err := client.SendMail(a.Address, append(append([]string{}, out.To...), out.Cc...), &buf); err != nil {
		var se *smtp.SMTPError
		if errors.As(err, &se) {
			return fmt.Errorf("%w: %s", ErrRefused, se.Message)
		}
		return ErrServer
	}
	client.Quit()
	return nil
}
