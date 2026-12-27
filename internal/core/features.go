package core

import (
	"database/sql"
	"errors"
)

// Feature är en funktion som sysop kan slå av och på för ett konto.
// Chatten och det som hör till själva kontot är alltid på.
type Feature string

const (
	FeatureProjects Feature = "projects"
	FeatureGitHub   Feature = "github"
	FeatureMail     Feature = "mail"
	FeatureRun      Feature = "run"
	FeatureDoors    Feature = "doors"
	FeatureUpload   Feature = "upload"
	FeatureTower    Feature = "ormtornet"
	FeatureBoard    Feature = "board" // skriva på anslagstavlan; alla får läsa den
)

// FeatureInfo beskriver en funktion för sysop-menyn.
type FeatureInfo struct {
	Feature Feature
	Name    string
	Default bool // gäller för konton där sysop inte har valt något
	Enabled bool // för kontot i fråga
}

// features är alla funktioner, i den ordning de visas. Att en funktion
// är påslagen för ett konto betyder bara att kontot får använda den om
// den finns; GitHub och e-post byggs senare.
var features = []FeatureInfo{
	{Feature: FeatureProjects, Name: "Projekt", Default: true},
	{Feature: FeatureGitHub, Name: "GitHub", Default: false},
	{Feature: FeatureMail, Name: "E-post", Default: false},
	{Feature: FeatureDoors, Name: "Doors", Default: true},
	{Feature: FeatureRun, Name: "Köra kod", Default: false},
	{Feature: FeatureUpload, Name: "Ladda upp filer", Default: false},
	{Feature: FeatureTower, Name: "Ormtornet", Default: true},
	{Feature: FeatureBoard, Name: "Skriva på anslagstavlan", Default: true},
}

// ErrRunOff betyder att servern inte kör kod i containrar.
var ErrRunOff = errors.New("att köra kod är inte påslaget på den här servern")

// RunAccess kontrollerar att aktören får köra projektets kod i en
// container: servern har det påslaget, kontot har funktionen och är med
// i projektet. Läsrätt räcker, eftersom inget förs tillbaka.
func (c *Core) RunAccess(actorID, projectID int64) (Account, Project, error) {
	a, err := c.allowed(c.db, actorID, FeatureRun)
	if err != nil {
		return a, Project{}, err
	}
	if !c.opts.Containers {
		return a, Project{}, ErrRunOff
	}
	_, p, err := c.member(c.db, actorID, projectID)
	return a, p, err
}

// DoorAccess kontrollerar att aktören får starta doors, och ger kontot
// som det ser ut just nu.
func (c *Core) DoorAccess(actorID int64) (Account, error) {
	return c.allowed(c.db, actorID, FeatureDoors)
}

// ErrTowerOff betyder att Ormtornet inte finns på servern.
var ErrTowerOff = errors.New("Ormtornet är inte påslaget på den här servern")

// TowerAccess kontrollerar att aktören får spela Ormtornet.
func (c *Core) TowerAccess(actorID int64) error {
	_, err := c.allowed(c.db, actorID, FeatureTower)
	if err == nil && !c.opts.Tower {
		err = ErrTowerOff
	}
	return err
}

var ErrFeatureOff = errors.New("funktionen är inte påslagen för ditt konto, be sysop om den")

func featureDefault(f Feature) (def, known bool) {
	for _, info := range features {
		if info.Feature == f {
			return info.Default, true
		}
	}
	return false, false
}

// enabled säger om funktionen är påslagen för kontot.
func (c *Core) enabled(q querier, accountID int64, f Feature) (bool, error) {
	def, _ := featureDefault(f)
	var on bool
	err := q.QueryRow(`SELECT enabled FROM account_features WHERE account_id = ? AND feature = ?`, accountID, f).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	return on, err
}

// allowed är som active men kräver dessutom att funktionen är påslagen
// för aktören. Allt som hör till en funktion börjar här.
func (c *Core) allowed(q querier, actorID int64, f Feature) (Account, error) {
	a, err := c.active(q, actorID)
	if err != nil {
		return a, err
	}
	on, err := c.enabled(q, actorID, f)
	if err != nil {
		return a, err
	}
	if !on {
		return a, ErrFeatureOff
	}
	return a, nil
}

// Can säger om aktören får använda funktionen. Gränssnittet använder det
// för att visa rätt menyval; det är allowed som säger nej.
func (c *Core) Can(actorID int64, f Feature) bool {
	_, err := c.allowed(c.db, actorID, f)
	return err == nil
}

// Features listar funktionerna och om de är påslagna för kontot. Var och
// en får se sina egna, sysop får se allas.
func (c *Core) Features(actorID, accountID int64) ([]FeatureInfo, error) {
	actor, err := c.active(c.db, actorID)
	if err != nil {
		return nil, err
	}
	if actorID != accountID && !actor.IsSysop() {
		return nil, ErrForbidden
	}
	list := make([]FeatureInfo, len(features))
	for i, info := range features {
		if info.Enabled, err = c.enabled(c.db, accountID, info.Feature); err != nil {
			return nil, err
		}
		list[i] = info
	}
	return list, nil
}

// SetFeature slår av eller på en funktion för ett konto. Bara för sysop.
// Ändringen gäller direkt, även i kontots pågående sessioner.
func (c *Core) SetFeature(actorID, accountID int64, f Feature, on bool) error {
	err := c.inTx(func(tx *sql.Tx) error {
		if _, err := c.sysop(tx, actorID); err != nil {
			return err
		}
		if _, known := featureDefault(f); !known {
			return ErrNotFound
		}
		target, err := scanAccount(tx.QueryRow(`SELECT `+accountColumns+` FROM accounts WHERE id = ?`, accountID))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`
			INSERT INTO account_features (account_id, feature, enabled) VALUES (?, ?, ?)
			ON CONFLICT (account_id, feature) DO UPDATE SET enabled = excluded.enabled`, accountID, f, on); err != nil {
			return err
		}
		action := "feature.off"
		if on {
			action = "feature.on"
		}
		return c.audit(tx, &actorID, action, target.Name, string(f))
	})
	if err == nil {
		c.opts.Notifier.AccountChanged(accountID)
	}
	return err
}
