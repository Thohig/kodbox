package line

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"kodbox/internal/core"
	"kodbox/internal/files"
)

// FileCall är en sftp-klient som vill hämta från eller skicka till
// filarkivet. Nyckeln är redan kontrollerad av SSH-servern.
type FileCall struct {
	Key    ssh.PublicKey
	Client string // det gränser räknas per

	In      io.Reader
	Out     io.Writer
	Close   func() // bryter anslutningen, så att en läsning som väntar släpper
	Context context.Context
}

// SFTP kör en sftp-anslutning mot filarkivet och ger slutkoden.
//
// Klienten ser ett träd som inte finns på disk: en mapp per area, och
// under "projekt" en mapp per projekt den är med i. Varje sak klienten
// ber om går genom core, som kontrollerar behörigheten med kontot som
// det ser ut just då. Inget annat än filarkivet går att nå den här
// vägen.
func (s *Server) SFTP(call FileCall) int {
	if s.Files == nil || !s.core.FilesEnabled() {
		return 1
	}
	account, err := s.core.Login(call.Key)
	if err != nil {
		return 1 // sftp har ingen plats att visa en förklaring på
	}
	if !s.filesPerAccount.Acquire(account.Name) {
		return 1
	}
	defer s.filesPerAccount.Release(account.Name)
	if !s.filesTotal.Acquire("alla") {
		return 1
	}
	defer s.filesTotal.Release("alla")

	ctx, cancel := context.WithTimeout(call.Context, time.Duration(s.cfg.Files.WithDefaults().Minutes)*time.Minute)
	defer cancel()
	defer context.AfterFunc(s.stopping, cancel)() // programmet stängs

	h := &fileHandler{s: s, account: account}
	server := sftp.NewRequestServer(stream{call.In, call.Out, call.Close}, sftp.Handlers{FileGet: h, FilePut: h, FileCmd: h, FileList: h})
	defer context.AfterFunc(ctx, func() { server.Close() })()

	started := time.Now()
	err = server.Serve()
	s.log.Info("sftp", "konto", account.Name, "tid", time.Since(started).Round(time.Millisecond))
	if err != nil && !errors.Is(err, io.EOF) {
		return 1
	}
	return 0
}

// stream gör klientens två strömmar till det sftp-servern vill ha.
type stream struct {
	io.Reader
	io.Writer
	close func()
}

func (s stream) Close() error {
	if s.close != nil {
		s.close()
	}
	return nil
}

// fileHandler svarar på en sftp-klients frågor för ett konto.
type fileHandler struct {
	s       *Server
	account core.Account
}

// fxError är ett fel med både en kod som sftp-klienten förstår och en
// förklaring på svenska.
type fxError struct {
	text string
	code error
}

func (e fxError) Error() string { return e.text }
func (e fxError) Unwrap() error { return e.code }

// fx gör om ett fel från core till ett som sftp-klienten förstår.
func fx(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, core.ErrNotFound):
		return os.ErrNotExist
	case errors.Is(err, core.ErrFeatureOff), errors.Is(err, core.ErrReadOnly), errors.Is(err, core.ErrForbidden),
		errors.Is(err, core.ErrNotOwner), errors.Is(err, core.ErrDisabled), errors.Is(err, core.ErrFilesOff):
		return fxError{"Kodbox: " + err.Error(), sftp.ErrSSHFxPermissionDenied}
	case errors.Is(err, files.ErrTooBig):
		return fxError{"Kodbox: " + core.ErrFileTooBig.Error(), sftp.ErrSSHFxFailure}
	}
	return fxError{"Kodbox: " + err.Error(), sftp.ErrSSHFxFailure}
}

var errUnsupported = fxError{"Kodbox: det går inte i filarkivet", sftp.ErrSSHFxOpUnsupported}

// place är det en sökväg pekar på.
type place struct {
	root     bool           // "/"
	projects bool           // "/projekt"
	area     *core.FileArea // en area, eller arean som filen ligger i
	file     string         // filens namn, tomt för en mapp
}

// resolve tolkar en sökväg från klienten. Arean slås upp genom core, så
// en area kontot inte får se finns inte.
func (h *fileHandler) resolve(name string) (place, error) {
	parts := strings.FieldsFunc(path.Clean("/"+name), func(r rune) bool { return r == '/' })
	project := len(parts) > 0 && parts[0] == core.ProjectAreas
	if project {
		parts = parts[1:]
	}
	switch {
	case len(parts) == 0:
		return place{root: !project, projects: project}, nil
	case len(parts) > 2:
		return place{}, os.ErrNotExist
	}
	area, err := h.s.core.FileAreaByName(h.account.ID, parts[0], project)
	if err != nil {
		return place{}, fx(err)
	}
	p := place{area: &area}
	if len(parts) == 2 {
		p.file = parts[1]
	}
	return p, nil
}

// Filelist svarar på ls och på frågor om en enskild sökväg.
func (h *fileHandler) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	p, err := h.resolve(r.Filepath)
	if err != nil {
		return nil, err
	}
	c, id := h.s.core, h.account.ID
	switch r.Method {
	case "List":
		var list listing
		switch {
		case p.root, p.projects:
			areas, err := c.FileAreas(id)
			if err != nil {
				return nil, fx(err)
			}
			projects := false
			for _, a := range areas {
				if (a.ProjectID != 0) == p.projects {
					list = append(list, dirEntry(a.Name))
				}
				projects = projects || a.ProjectID != 0
			}
			if p.root && projects {
				list = append(list, dirEntry(core.ProjectAreas))
			}
		case p.file == "":
			all, err := c.Files(id, p.area.ID)
			if err != nil {
				return nil, fx(err)
			}
			for _, f := range all {
				list = append(list, fileEntry(f))
			}
		default:
			return nil, fxError{"Kodbox: det är ingen mapp", sftp.ErrSSHFxFailure}
		}
		return list, nil
	case "Stat", "Lstat":
		switch {
		case p.root:
			return listing{dirEntry("/")}, nil
		case p.projects:
			return listing{dirEntry(core.ProjectAreas)}, nil
		case p.file == "":
			return listing{dirEntry(p.area.Name)}, nil
		}
		f, err := c.FileByName(id, p.area.ID, p.file)
		if err != nil {
			return nil, fx(err)
		}
		return listing{fileEntry(f)}, nil
	}
	return nil, errUnsupported
}

// Fileread öppnar en fil för hämtning. Varje öppning räknas som en
// hämtning.
func (h *fileHandler) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	p, err := h.resolve(r.Filepath)
	if err != nil {
		return nil, err
	}
	if p.file == "" {
		return nil, fxError{"Kodbox: det är en mapp", sftp.ErrSSHFxFailure}
	}
	c, id := h.s.core, h.account.ID
	f, err := c.FileByName(id, p.area.ID, p.file)
	if err == nil {
		f, err = c.FetchFile(id, f.ID)
	}
	if err != nil {
		return nil, fx(err)
	}
	file, err := h.s.Files.Open(f.Blob)
	if err != nil {
		h.s.log.Error("sftp: innehållet saknas på disk", "fil", f.Path(), "fel", err)
		return nil, os.ErrNotExist
	}
	h.s.log.Info("sftp: hämtar", "konto", h.account.Name, "fil", f.Path())
	return file, nil
}

// Filewrite tar emot en fil. Den syns först när klienten har stängt den
// utan fel, och fram till dess ligger en fil som ska ersättas kvar.
//
// En fil som finns skrivs bara om från början. Vill klienten fortsätta i
// den eller ändra en bit blir svaret nej, för resten av innehållet skulle
// gå förlorat.
func (h *fileHandler) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	p, err := h.resolve(r.Filepath)
	if err != nil {
		return nil, err
	}
	if p.file == "" {
		return nil, fxError{"Kodbox: lägg filen i en area, till exempel put fil.zip /verktyg/", sftp.ErrSSHFxPermissionDenied}
	}
	flags := r.Pflags()
	replace := flags.Trunc && !flags.Excl && !flags.Append
	room, err := h.s.core.UploadRoom(h.account.ID, p.area.ID, p.file, replace)
	if err != nil {
		return nil, fx(err)
	}
	upload, err := h.s.Files.Create(room)
	if err != nil {
		h.s.log.Error("sftp: börja uppladdning", "fel", err)
		return nil, fxError{"Kodbox: tekniskt fel", sftp.ErrSSHFxFailure}
	}
	return &incoming{h: h, upload: upload, areaID: p.area.ID, name: p.file, replace: replace}, nil
}

// incoming är en fil på väg in.
type incoming struct {
	h       *fileHandler
	upload  *files.Upload
	areaID  int64
	name    string
	replace bool // får ersätta en fil som finns

	mu     sync.Mutex
	failed bool
}

func (in *incoming) WriteAt(p []byte, off int64) (int, error) {
	n, err := in.upload.WriteAt(p, off)
	return n, fx(err)
}

// TransferError anropas när överföringen bröts, till exempel för att
// klienten försvann. Då ska det som hann komma inte bli en fil.
func (in *incoming) TransferError(error) {
	in.mu.Lock()
	in.failed = true
	in.mu.Unlock()
}

// Close anropas när klienten har stängt filen. Först då räknas summan
// och filen antecknas i core, som kontrollerar reglerna en gång till.
func (in *incoming) Close() error {
	in.mu.Lock()
	failed := in.failed
	in.mu.Unlock()
	if failed {
		in.upload.Abort()
		return nil
	}
	s := in.h.s
	blob, size, sum, err := in.upload.Commit()
	if err != nil {
		return fx(err)
	}
	f, err := s.core.AddFile(in.h.account.ID, in.areaID, in.name, blob, size, sum, in.replace)
	if err != nil {
		s.Files.Delete(blob)
		return fx(err)
	}
	s.log.Info("sftp: tog emot", "konto", in.h.account.Name, "fil", f.Path(), "storlek", size)
	return nil
}

// Filecmd tar hand om det som ändrar något utan att föra över en fil.
// Det som går är att ta bort en fil och byta namn på den. Rättigheter och tider på
// filerna finns inte, så att sätta dem godtas utan att något händer:
// annars misslyckas scp efter en lyckad överföring.
func (h *fileHandler) Filecmd(r *sftp.Request) error {
	switch r.Method {
	case "Setstat":
		return nil
	case "Remove":
		p, err := h.resolve(r.Filepath)
		if err != nil {
			return err
		}
		if p.file == "" {
			return errUnsupported
		}
		c, id := h.s.core, h.account.ID
		f, err := c.FileByName(id, p.area.ID, p.file)
		if err == nil {
			err = c.DeleteFile(id, f.ID)
		}
		return fx(err)
	case "Rename":
		return h.rename(r, false)
	}
	return errUnsupported
}

// PosixRename är namnbytet som får ersätta en fil som finns. Så gör
// klienter som först skickar filen under ett tillfälligt namn.
func (h *fileHandler) PosixRename(r *sftp.Request) error { return h.rename(r, true) }

func (h *fileHandler) rename(r *sftp.Request, replace bool) error {
	from, err := h.resolve(r.Filepath)
	if err != nil {
		return err
	}
	to, err := h.resolve(r.Target)
	if err != nil {
		return err
	}
	if from.file == "" || to.file == "" {
		return errUnsupported
	}
	if from.area.ID != to.area.ID {
		return fxError{"Kodbox: det går inte att flytta filer mellan areor. Kopiera filen och ta bort den gamla", sftp.ErrSSHFxOpUnsupported}
	}
	c, id := h.s.core, h.account.ID
	f, err := c.FileByName(id, from.area.ID, from.file)
	if err == nil {
		_, err = c.RenameFile(id, f.ID, to.file, replace)
	}
	if err == nil {
		h.s.log.Info("sftp: bytte namn", "konto", h.account.Name, "fil", f.Path(), "till", to.file)
	}
	return fx(err)
}

// listing är en färdig lista med mappar eller filer.
type listing []os.FileInfo

func (l listing) ListAt(out []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(out, l[offset:])
	if int(offset)+n >= len(l) {
		return n, io.EOF
	}
	return n, nil
}

// entry är en mapp eller fil så som sftp-klienten ser den.
type entry struct {
	name string
	size int64
	mode os.FileMode
	at   time.Time
}

func (e entry) Name() string       { return e.name }
func (e entry) Size() int64        { return e.size }
func (e entry) Mode() os.FileMode  { return e.mode }
func (e entry) ModTime() time.Time { return e.at }
func (e entry) IsDir() bool        { return e.mode.IsDir() }
func (e entry) Sys() any           { return nil }

func dirEntry(name string) entry { return entry{name: name, mode: os.ModeDir | 0o755} }

func fileEntry(f core.File) entry {
	return entry{name: f.Name, size: f.Size, mode: 0o644, at: f.At}
}
