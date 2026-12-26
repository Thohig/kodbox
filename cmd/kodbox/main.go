// Kodbox: en BBS över SSH.
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"time"

	"golang.org/x/crypto/ssh"

	"kodbox/internal/config"
	"kodbox/internal/core"
	"kodbox/internal/store"
)

const usage = `Användning: kodbox [-config fil] <kommando>

Kommandon:
  serve                       starta servern
  sysop <namn> <nyckelfil>    skapa ett sysop-konto med en publik SSH-nyckel
  invite                      skapa en inbjudningskod
  migrate                     kör databasmigreringar och visa version
  backup [fil]                skriv en kopia av databasen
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
	db, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer db.Close()

	app := core.New(db, core.Options{})
	switch args[0] {
	case "sysop":
		return cmdSysop(app, args[1:])
	case "invite":
		return cmdInvite(app)
	case "migrate":
		return cmdMigrate(db)
	case "backup":
		return cmdBackup(db, args[1:])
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

func cmdBackup(db *sql.DB, args []string) error {
	dest := "backup/kodbox-" + time.Now().Format("20060102-150405") + ".db"
	if len(args) > 0 {
		dest = args[0]
	}
	if err := store.Backup(db, dest); err != nil {
		return err
	}
	fmt.Println("Backup skriven till", dest)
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
