// Package config läser kodbox.toml och fyller i standardvärden.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"time"
	_ "time/tzdata" // tidszonerna följer med i binären, så att servern inte behöver ha dem

	"github.com/BurntSushi/toml"
)

type Config struct {
	Listen  string `toml:"listen"`
	DataDir string `toml:"data_dir"`
	Limits  Limits `toml:"limits"`

	// Host är adressen användarna når servern på. Den visas i
	// anvisningarna för git clone. Tom = "kodbox".
	Host string `toml:"host"`

	// BackupKeepDays är hur länge "kodbox backup <mapp>" sparar sina
	// egna äldre backuper i mappen. 0 = ta aldrig bort något.
	BackupKeepDays int `toml:"backup_keep_days"`

	GitHub     GitHub     `toml:"github"`
	Mail       Mail       `toml:"mail"`
	Containers Containers `toml:"containers"`
	Files      Files      `toml:"files"`
	Ormtornet  Ormtornet  `toml:"ormtornet"`
	Weather    Weather    `toml:"weather"`

	// SecretKeyFile är nyckelfilen för hemligheter i databasen. Tom
	// betyder secret.key i data_dir. Skapas vid första starten.
	SecretKeyFile string `toml:"secret_key_file"`

	// Timezone är tidszonen för alla klockslag som visas och loggas,
	// oavsett vad serverns egen klocka är inställd på.
	Timezone string `toml:"timezone"`

	// Bara för delad drift (kodbox gateway + kodbox backend).
	Socket             string `toml:"socket"`               // tom = kodbox.sock i data_dir
	RestartWaitSeconds int    `toml:"restart_wait_seconds"` // så länge håller växeln linjen
}

type Limits struct {
	ConnectionsPerIPPerMinute int `toml:"connections_per_ip_per_minute"`
	MaxSessions               int `toml:"max_sessions"`
	SessionsPerAccount        int `toml:"sessions_per_account"`
	GuestsTotal               int `toml:"guests_total"`
	GuestsPerIP               int `toml:"guests_per_ip"`
	GuestTimeoutSeconds       int `toml:"guest_timeout_seconds"`
	CodeAttemptsPerConnection int `toml:"code_attempts_per_connection"`
	CodeAttemptsPerIPPerHour  int `toml:"code_attempts_per_ip_per_hour"`
	ChatMessages              int `toml:"chat_messages"`
	ChatWindowSeconds         int `toml:"chat_window_seconds"`
	ChatMaxLength             int `toml:"chat_max_length"`
	IdleTimeoutMinutes        int `toml:"idle_timeout_minutes"`
	AwayMinutes               int `toml:"away_minutes"`
	ProjectsPerAccount        int `toml:"projects_per_account"`
	ProjectMembers            int `toml:"project_members"`
	ProjectMaxMB              int `toml:"project_max_mb"`
	GitMinutes                int `toml:"git_minutes"`
}

// Default ger de värden som gäller när inget annat står i konfigfilen.
func Default() Config {
	return Config{
		Listen:             "127.0.0.1:2222",
		DataDir:            "data",
		RestartWaitSeconds: 60,
		Timezone:           "Europe/Stockholm",
		BackupKeepDays:     14,
		Weather:            Weather{Place: "Göteborg", Latitude: 57.71, Longitude: 11.97},
		Limits: Limits{
			ConnectionsPerIPPerMinute: 10,
			MaxSessions:               200,
			SessionsPerAccount:        5,
			GuestsTotal:               10,
			GuestsPerIP:               2,
			GuestTimeoutSeconds:       120,
			CodeAttemptsPerConnection: 3,
			CodeAttemptsPerIPPerHour:  5,
			ChatMessages:              5,
			ChatWindowSeconds:         10,
			ChatMaxLength:             500,
			IdleTimeoutMinutes:        120,
			AwayMinutes:               10,
			ProjectsPerAccount:        10,
			ProjectMembers:            20,
			ProjectMaxMB:              100,
			GitMinutes:                10,
		},
	}
}

// Load läser konfigfilen. Saknas filen används standardvärdena.
func Load(path string) (Config, error) {
	cfg := Default()
	meta, err := toml.DecodeFile(path, &cfg)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("läsa %s: %w", path, err)
	}
	if extra := meta.Undecoded(); len(extra) > 0 {
		return cfg, fmt.Errorf("%s: okänd inställning %q", path, extra[0].String())
	}
	return cfg, cfg.validate()
}

func (c Config) validate() error {
	l := c.Limits
	for name, v := range map[string]int{
		"connections_per_ip_per_minute": l.ConnectionsPerIPPerMinute,
		"max_sessions":                  l.MaxSessions,
		"sessions_per_account":          l.SessionsPerAccount,
		"guests_total":                  l.GuestsTotal,
		"guests_per_ip":                 l.GuestsPerIP,
		"guest_timeout_seconds":         l.GuestTimeoutSeconds,
		"code_attempts_per_connection":  l.CodeAttemptsPerConnection,
		"code_attempts_per_ip_per_hour": l.CodeAttemptsPerIPPerHour,
		"chat_messages":                 l.ChatMessages,
		"chat_window_seconds":           l.ChatWindowSeconds,
		"chat_max_length":               l.ChatMaxLength,
		"idle_timeout_minutes":          l.IdleTimeoutMinutes,
		"away_minutes":                  l.AwayMinutes,
		"projects_per_account":          l.ProjectsPerAccount,
		"project_members":               l.ProjectMembers,
		"project_max_mb":                l.ProjectMaxMB,
		"git_minutes":                   l.GitMinutes,
	} {
		if v <= 0 {
			return fmt.Errorf("limits.%s måste vara större än 0", name)
		}
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil || c.Timezone == "" {
		return fmt.Errorf("timezone %q är ingen tidszon jag känner till, prova till exempel Europe/Stockholm", c.Timezone)
	}
	if f := c.Files; f.MaxFileMB < 0 || f.PerAccountMB < 0 || f.TotalMB < 0 || f.Minutes < 0 {
		return errors.New("värdena under [files] får inte vara negativa")
	}
	if w := c.Weather; w.Enabled && (w.Place == "" || w.Latitude < -90 || w.Latitude > 90 || w.Longitude < -180 || w.Longitude > 180) {
		return errors.New("[weather] behöver place, och latitude och longitude i grader")
	}
	if c.RestartWaitSeconds <= 0 {
		return errors.New("restart_wait_seconds måste vara större än 0")
	}
	if c.Listen == "" || c.DataDir == "" {
		return errors.New("listen och data_dir får inte vara tomma")
	}
	return nil
}

func (c Config) DBPath() string      { return filepath.Join(c.DataDir, "kodbox.db") }
func (c Config) HostKeyPath() string { return filepath.Join(c.DataDir, "host_ed25519") }

// Location är tidszonen som klockslag visas i. Load har redan
// kontrollerat att den finns.
func (c Config) Location() *time.Location {
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// ProjectsDir är där projektens Git-arkiv ligger.
func (c Config) ProjectsDir() string { return filepath.Join(c.DataDir, "projects") }

// GitHub är kopplingen till GitHub. Den är avstängd som standard. Även
// när den är på bestämmer sysop per medlem, och varje medlem lägger in
// sin egen token.
type GitHub struct {
	Enabled bool   `toml:"enabled"`
	API     string `toml:"api"` // tom = https://api.github.com
	Web     string `toml:"web"` // tom = https://github.com
}

func (g GitHub) APIURL() string {
	if g.API != "" {
		return g.API
	}
	return "https://api.github.com"
}

func (g GitHub) WebURL() string {
	if g.Web != "" {
		return g.Web
	}
	return "https://github.com"
}

// Containers är att köra projektens kod i isolerade containrar med
// Podman. Avstängt som standard, och även när det är på bestämmer sysop
// per medlem.
type Containers struct {
	Enabled    bool    `toml:"enabled"`
	Command    string  `toml:"command"`     // tom = podman
	Socket     string  `toml:"socket"`      // Podmans socket hos en annan användare
	Image      string  `toml:"image"`       // måste finnas hämtad på servern
	MemoryMB   int     `toml:"memory_mb"`   // 0 = 512
	DiskMB     int     `toml:"disk_mb"`     // 0 = 128, räknas in i minnet
	CPUs       float64 `toml:"cpus"`        // 0 = 1
	PIDs       int     `toml:"pids"`        // 0 = 128
	Hours      int     `toml:"hours"`       // 0 = 2, sedan stoppas containern
	PerAccount int     `toml:"per_account"` // 0 = 2
	Total      int     `toml:"total"`       // 0 = 4
}

func or[T int | float64 | string](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}

// WithDefaults fyller i det som inte är satt.
func (c Containers) WithDefaults() Containers {
	c.Command = or(c.Command, "podman")
	c.MemoryMB, c.DiskMB = or(c.MemoryMB, 512), or(c.DiskMB, 128)
	c.CPUs, c.PIDs, c.Hours = or(c.CPUs, 1), or(c.PIDs, 128), or(c.Hours, 2)
	c.PerAccount, c.Total = or(c.PerAccount, 2), or(c.Total, 4)
	return c
}

// Files är filarkivet: areor med filer som medlemmarna delar, och som
// hämtas och skickas med sftp. Avstängt som standard. Även när det är
// på bestämmer sysop per medlem vem som får ladda upp.
type Files struct {
	Enabled      bool `toml:"enabled"`
	MaxFileMB    int  `toml:"max_file_mb"`    // 0 = 50, största fil
	PerAccountMB int  `toml:"per_account_mb"` // 0 = 200, utrymme per konto
	TotalMB      int  `toml:"total_mb"`       // 0 = 2000, utrymme sammanlagt
	Approve      bool `toml:"approve"`        // nya filer i de vanliga areorna väntar på sysop
	Minutes      int  `toml:"minutes"`        // 0 = 30, längsta tid för en sftp-anslutning
}

// WithDefaults fyller i det som inte är satt.
func (f Files) WithDefaults() Files {
	f.MaxFileMB, f.PerAccountMB, f.TotalMB = or(f.MaxFileMB, 50), or(f.PerAccountMB, 200), or(f.TotalMB, 2000)
	f.Minutes = or(f.Minutes, 30)
	return f
}

// FilesDir är där filarkivets filer ligger.
func (c Config) FilesDir() string { return filepath.Join(c.DataDir, "files") }

// Mail är e-postklienten mot medlemmarnas egna brevlådor. Avstängd som
// standard, och även när den är på bestämmer sysop per medlem.
type Mail struct {
	Enabled bool `toml:"enabled"`
}

// Ormtornet är spelet Ormtornet, som körs på en egen server. Utan adress
// finns det inte i Kodbox.
type Ormtornet struct {
	Server string `toml:"server"` // tornväktarens adress, till exempel https://example.org/ormtornet
	Origin string `toml:"origin"` // tom = ssh://kodbox; måste vara godkänd hos tornväktaren (-origins)
}

func (o Ormtornet) Enabled() bool { return o.Server != "" }

func (o Ormtornet) OriginURL() string { return or(o.Origin, "ssh://kodbox") }

// Weather är väderrutan på huvudmenyn, med prognosen från SMHI. Avstängd
// som standard, eftersom servern då frågar någon annan.
type Weather struct {
	Enabled   bool    `toml:"enabled"`
	Place     string  `toml:"place"`
	Latitude  float64 `toml:"latitude"`
	Longitude float64 `toml:"longitude"`
	API       string  `toml:"api"` // tom = SMHI
}

// SecretKeyPath är nyckelfilen som hemligheter i databasen krypteras
// med. Den ska inte ligga i samma backup som databasen.
func (c Config) SecretKeyPath() string {
	if c.SecretKeyFile != "" {
		return c.SecretKeyFile
	}
	return filepath.Join(c.DataDir, "secret.key")
}

// DraftsDir är där editorns osparade ändringar ligger.
func (c Config) DraftsDir() string { return filepath.Join(c.DataDir, "drafts") }

// SocketPath är där växeln och programmet bakom den möts.
func (c Config) SocketPath() string {
	if c.Socket != "" {
		return c.Socket
	}
	return filepath.Join(c.DataDir, "kodbox.sock")
}

func (c Config) RestartWait() time.Duration {
	return time.Duration(c.RestartWaitSeconds) * time.Second
}

func (l Limits) GuestTimeout() time.Duration {
	return time.Duration(l.GuestTimeoutSeconds) * time.Second
}
func (l Limits) ChatWindow() time.Duration {
	return time.Duration(l.ChatWindowSeconds) * time.Second
}
func (l Limits) AwayAfter() time.Duration {
	return time.Duration(l.AwayMinutes) * time.Minute
}
func (l Limits) IdleTimeout() time.Duration {
	return time.Duration(l.IdleTimeoutMinutes) * time.Minute
}
