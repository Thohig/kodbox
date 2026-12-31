// Kodbox: en BBS över SSH.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/edit"
	"kodbox/internal/files"
	"kodbox/internal/ghwatch"
	"kodbox/internal/github"
	"kodbox/internal/hub"
	"kodbox/internal/limits"
	"kodbox/internal/line"
	"kodbox/internal/mail"
	"kodbox/internal/ormtornet"
	"kodbox/internal/relay"
	"kodbox/internal/repo"
	"kodbox/internal/sshd"
	"kodbox/internal/store"
	"kodbox/internal/vault"
	"kodbox/internal/weather"
)

const usage = `Användning: kodbox [-config fil] <kommando>

Kommandon:
  serve                       starta servern, allt i ett program
  gateway                     starta bara växeln som håller SSH-linjerna
  backend                     starta Kodbox bakom växeln
  sysop <namn> <nyckelfil>    skapa ett sysop-konto med en publik SSH-nyckel
  invite                      skapa en inbjudningskod
  example <ägare> [projekt]   skapa hello-world, go-grunder eller python-grunder
  archive-example <konto>     lägg exempelfiler i filarkivet
  migrate                     kör databasmigreringar och visa version
  backup [mapp eller fil]     skriv en kopia av databasen, projektens kod och filarkivet
`

func main() {
	configPath := flag.String("config", "kodbox.toml", "sökväg till konfigfilen")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()

	if err := run(*configPath, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "kodbox:", err)
		os.Exit(1)
	}
}

func run(configPath string, args []string) error {
	if len(args) == 0 {
		flag.Usage()
		return nil
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	// Alla klockslag, i gränssnittet och i loggen, visas i konfigens
	// tidszon. Databasen lagrar tid utan tidszon, så den påverkas inte.
	time.Local = cfg.Location()
	if args[0] == "gateway" {
		return cmdGateway(cfg) // växeln öppnar aldrig databasen
	}
	db, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer db.Close()

	switch args[0] {
	case "serve":
		return cmdServe(cfg, db)
	case "backend":
		return cmdBackend(cfg, db)
	}
	app := core.New(db, core.Options{})
	switch args[0] {
	case "example":
		repos, err := repo.New(cfg.ProjectsDir())
		if err != nil {
			return err
		}
		l := cfg.Limits
		withRepos := core.New(db, core.Options{Repos: repos, ProjectsPerAccount: l.ProjectsPerAccount, MembersPerProject: l.ProjectMembers})
		return cmdExample(cfg, withRepos, repos, args[1:])
	case "archive-example":
		fl := cfg.Files.WithDefaults()
		if !fl.Enabled {
			return fmt.Errorf("filarkivet är inte påslaget: sätt enabled = true under [files] i konfigen")
		}
		archive, err := files.New(cfg.FilesDir())
		if err != nil {
			return err
		}
		withFiles := core.New(db, core.Options{Files: core.FileLimits{Enabled: true}, Blobs: archive})
		return cmdArchiveExample(cfg, withFiles, archive, args[1:])
	case "sysop":
		return cmdSysop(app, args[1:])
	case "invite":
		return cmdInvite(app)
	case "migrate":
		return cmdMigrate(db)
	case "backup":
		return cmdBackup(cfg, db, args[1:])
	default:
		flag.Usage()
		return fmt.Errorf("okänt kommando %q", args[0])
	}
}

func cmdMigrate(db *sql.DB) error {
	// store.Open har redan kört migreringarna.
	v, err := store.Version(db)
	if err != nil {
		return err
	}
	fmt.Printf("Databasen står på version %d.\n", v)
	return nil
}

// cmdBackup skriver en kopia av databasen och en av projektens kod.
// Utan argument, eller med en mapp, får filerna tidsstämplade namn, och
// Kodbox egna backuper i mappen som är äldre än backup_keep_days tas
// bort. Med ett filnamn skrivs databasen dit och koden bredvid.
func cmdBackup(cfg config.Config, db *sql.DB, args []string) error {
	dir, dbFile := "backup", ""
	if len(args) > 0 {
		if info, err := os.Stat(args[0]); (err == nil && info.IsDir()) || strings.HasSuffix(args[0], "/") {
			dir = args[0]
		} else {
			dbFile = args[0]
		}
	}
	now := time.Now()
	codeFile := strings.TrimSuffix(dbFile, ".db") + "-projects.tar.gz"
	if dbFile == "" {
		base := filepath.Join(dir, store.BackupPrefix+now.Format(store.BackupStamp))
		dbFile, codeFile = base+".db", base+"-projects.tar.gz"
	}
	if err := store.Backup(db, dbFile); err != nil {
		return err
	}
	fmt.Println("Databasen skriven till", dbFile)
	if err := store.ArchiveDir(cfg.ProjectsDir(), codeFile); err != nil {
		return err
	}
	fmt.Println("Projektens kod skriven till", codeFile)
	if cfg.Files.Enabled {
		archiveFile := strings.TrimSuffix(codeFile, "-projects.tar.gz") + "-files.tar.gz"
		if err := store.ArchiveDir(cfg.FilesDir(), archiveFile); err != nil {
			return err
		}
		fmt.Println("Filarkivets filer skrivna till", archiveFile)
	}
	if len(args) == 0 || dbFile != args[0] {
		if keep := cfg.BackupKeepDays; keep > 0 {
			n, err := store.Prune(dir, time.Duration(keep)*24*time.Hour, now)
			if err != nil {
				return err
			}
			if n > 0 {
				fmt.Printf("Tog bort %d backupfiler äldre än %d dagar.\n", n, keep)
			}
		}
	}
	return nil
}

func cmdSysop(app *core.Core, args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("skriv: kodbox sysop <namn> <nyckelfil>, t.ex. kodbox sysop Stefan ~/.ssh/id_ed25519.pub")
	}
	data, err := os.ReadFile(args[1])
	if err != nil {
		return err
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey(data)
	if err != nil {
		return fmt.Errorf("%s är ingen publik SSH-nyckel (ange .pub-filen): %w", args[1], err)
	}
	a, err := app.CreateSysop(args[0], key)
	if err != nil {
		return err
	}
	fmt.Printf("Sysop-kontot %s är skapat med nyckeln %s.\n", a.Name, core.Fingerprint(key))
	return nil
}

func cmdInvite(app *core.Core) error {
	code, err := app.CreateInviteFromServer()
	if err != nil {
		return err
	}
	fmt.Printf("Inbjudningskod: %s\nGäller en gång, i sju dagar. Den går inte att visa igen.\n", code)
	return nil
}

// newApp sätter ihop hubben, reglerna och sessionshanteringen.
func newApp(cfg config.Config, db *sql.DB, log *slog.Logger) (*line.Server, error) {
	l := cfg.Limits
	repos, err := repo.New(cfg.ProjectsDir())
	if err != nil {
		return nil, err
	}
	secrets, err := vault.Open(cfg.SecretKeyPath())
	if err != nil {
		return nil, fmt.Errorf("nyckelfilen för hemligheter: %w", err)
	}
	docs := edit.NewRooms(cfg.DraftsDir())
	var archive *files.Store
	var blobs core.Blobs
	fl := cfg.Files.WithDefaults()
	if fl.Enabled {
		if archive, err = files.New(cfg.FilesDir()); err == nil {
			err = archive.Sweep()
		}
		if err != nil {
			return nil, fmt.Errorf("filarkivet: %w", err)
		}
		blobs = archive
	}
	h := hub.New(l.MaxSessions, l.SessionsPerAccount)
	h.WatchIdle(l.AwayAfter())
	h.Quiet(15 * time.Second) // linjerna som växeln har hållit kommer tillbaka nu
	app := core.New(db, core.Options{
		Notifier:           h,
		ChatRate:           limits.NewRate(l.ChatMessages, l.ChatWindow()),
		ChatMaxLength:      l.ChatMaxLength,
		Repos:              line.ProjectFiles{Store: repos, Docs: docs},
		ProjectsPerAccount: l.ProjectsPerAccount,
		MembersPerProject:  l.ProjectMembers,
		Vault:              secrets,
		GitHub:             cfg.GitHub.Enabled,
		Mail:               cfg.Mail.Enabled,
		Containers:         cfg.Containers.Enabled,
		Tower:              cfg.Ormtornet.Enabled(),
		Files: core.FileLimits{Enabled: fl.Enabled, MaxFile: int64(fl.MaxFileMB) << 20,
			PerAccount: int64(fl.PerAccountMB) << 20, Total: int64(fl.TotalMB) << 20, Approve: fl.Approve},
		Blobs: blobs,
	})
	srv := line.New(cfg, app, h, repos, docs, log)
	srv.Files = archive
	srv.Doors = doors()
	if cfg.Containers.Enabled {
		srv.Boxes = newBoxes(cfg.Containers)
	}
	if cfg.Mail.Enabled {
		srv.Mail = &mail.Client{}
	}
	if cfg.GitHub.Enabled {
		srv.GitHub = github.New(cfg.GitHub.APIURL(), cfg.GitHub.WebURL())
		srv.WatchGitHub(ghwatch.Every)
	}
	if o := cfg.Ormtornet; o.Enabled() {
		if srv.Tower, err = ormtornet.New(o.Server, o.OriginURL()); err != nil {
			return nil, err
		}
	}
	if w := cfg.Weather; w.Enabled {
		srv.Weather = weather.New(w.API, w.Place, w.Latitude, w.Longitude, log)
	}
	return srv, nil
}

// fileHandler ger det som tar emot sftp, eller nil om filarkivet är
// avstängt. Då erbjuder SSH-servern ingen sftp alls.
func fileHandler(cfg config.Config, handle sshd.FileHandler) sshd.FileHandler {
	if !cfg.Files.Enabled {
		return nil
	}
	return handle
}

// onSignal kör stop vid Ctrl+C eller SIGTERM, med fem sekunder på sig.
// Kanalen stängs när stop är klar, så att programmet inte avslutas
// medan sessionerna fortfarande håller på att stängas.
func onSignal(log *slog.Logger, stop func(context.Context)) <-chan struct{} {
	stopped := make(chan struct{})
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		defer close(stopped)
		<-ctx.Done()
		cancel()
		log.Info("stänger")
		stopCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		stop(stopCtx)
	}()
	return stopped
}

// cmdServe kör allt i ett program. Enklast, men en omstart bryter linjerna.
func cmdServe(cfg config.Config, db *sql.DB) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	lines, err := newApp(cfg, db, log)
	if err != nil {
		return err
	}
	srv, err := sshd.New(cfg, log, func(t line.Terminal) {
		if restarting, _ := lines.Serve(t); restarting {
			fmt.Fprintln(t, line.RestartNotice)
			fmt.Fprintln(t, "NO CARRIER")
		}
	}, lines.Git, fileHandler(cfg, lines.SFTP))
	if err != nil {
		return err
	}
	stopped := onSignal(log, func(ctx context.Context) {
		lines.Shutdown(ctx)
		srv.Close()
	})
	log.Info("Kodbox lyssnar", "adress", cfg.Listen, "databas", cfg.DBPath())
	if err := srv.ListenAndServe(); err != nil {
		return err
	}
	<-stopped
	return nil
}

// cmdBackend kör Kodbox bakom växeln. Det är det här programmet som
// byts ut vid en uppdatering.
func cmdBackend(cfg config.Config, db *sql.DB) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	lines, err := newApp(cfg, db, log)
	if err != nil {
		return err
	}
	backend, err := relay.ListenBackend(cfg.SocketPath(), lines, log)
	if err != nil {
		return err
	}
	stopped := onSignal(log, backend.Shutdown)
	log.Info("Kodbox väntar bakom växeln", "socket", cfg.SocketPath(), "databas", cfg.DBPath())
	if err := backend.Serve(); err != nil {
		return err
	}
	<-stopped // Serve slutar när socketen stängs; vänta ut sessionerna
	return nil
}

// cmdGateway kör växeln: SSH-servern som håller linjerna och kopplar dem
// till programmet bakom. Den rör aldrig databasen.
func cmdGateway(cfg config.Config) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	gateway := relay.NewGateway(cfg.SocketPath(), cfg.RestartWait(), log)
	srv, err := sshd.New(cfg, log, gateway.Serve, gateway.Git, fileHandler(cfg, gateway.SFTP))
	if err != nil {
		return err
	}
	onSignal(log, func(context.Context) { srv.Close() })
	log.Info("Växeln lyssnar", "adress", cfg.Listen, "socket", cfg.SocketPath())
	return srv.ListenAndServe()
}
