// Kodbox: en BBS över SSH.
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"time"

	"kodbox/internal/config"
	"kodbox/internal/store"
)

const usage = `Användning: kodbox [-config fil] <kommando>

Kommandon:
  serve                       starta servern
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

	switch args[0] {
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
