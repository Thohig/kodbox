package core

import (
	"bytes"
	"errors"
	"testing"
)

func TestSecrets(t *testing.T) {
	f := newFixture(t)
	åsa, _ := f.member("Åsa")
	bo, _ := f.member("Bo")
	const token = "github_pat_11ABCDEFG0123456789_hemligtvärde"

	// GitHub är av som standard: då går det inte att lägga in något.
	if err := f.SetSecret(åsa.ID, SecretGitHub, token); !errors.Is(err, ErrFeatureOff) {
		t.Fatalf("utan funktionen: %v", err)
	}
	for _, a := range []Account{åsa, bo} {
		if err := f.SetFeature(f.sysop.ID, a.ID, FeatureGitHub, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"", "   ", "två ord", "rad\nbrytning", "styr\x1bkod"} {
		if err := f.SetSecret(åsa.ID, SecretGitHub, bad); !errors.Is(err, ErrBadSecret) {
			t.Fatalf("%q godtogs: %v", bad, err)
		}
	}
	if err := f.SetSecret(åsa.ID, "annat", token); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("okänd sort: %v", err)
	}
	if _, err := f.Secret(åsa.ID, SecretGitHub); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("innan något lagts in: %v", err)
	}

	if err := f.SetSecret(åsa.ID, SecretGitHub, "  "+token+"\n"); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Secret(åsa.ID, SecretGitHub); err != nil || got != token {
		t.Fatalf("läsa tillbaka: %q, %v", got, err)
	}
	info, err := f.SecretInfo(åsa.ID, SecretGitHub)
	if err != nil || info.Hint != "ärde" {
		t.Fatalf("info: %+v, %v", info, err)
	}

	// I databasen och i loggen står aldrig värdet.
	var sealed []byte
	f.db.QueryRow(`SELECT sealed FROM secrets WHERE account_id = ?`, åsa.ID).Scan(&sealed)
	if len(sealed) == 0 || bytes.Contains(sealed, []byte("hemligt")) || bytes.Contains(sealed, []byte("github_pat")) {
		t.Fatal("hemligheten ligger okrypterad i databasen")
	}
	log, _ := f.AuditLog(f.sysop.ID, 50)
	found := false
	for _, entry := range log {
		found = found || entry.Action == "secret.set" && entry.Detail == "github"
		if bytes.Contains([]byte(entry.Target+entry.Detail), []byte("hemligt")) {
			t.Fatal("hemligheten står i loggen")
		}
	}
	if !found {
		t.Fatal("att en hemlighet lades in loggades inte")
	}

	// Bo har ingen, och en rad som flyttas till Bo går inte att öppna.
	if _, err := f.Secret(bo.ID, SecretGitHub); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("Bo läser: %v", err)
	}
	if _, err := f.db.Exec(`INSERT INTO secrets (account_id, kind, sealed, hint, created_at) VALUES (?, 'github', ?, '', 0)`, bo.ID, sealed); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Secret(bo.ID, SecretGitHub); !errors.Is(err, ErrSecretBroken) {
		t.Fatalf("Bo öppnar Åsas rad: %v", err)
	}

	// Slås funktionen av går hemligheten inte att använda, men den går
	// att se att den finns och att ta bort.
	if err := f.SetFeature(f.sysop.ID, åsa.ID, FeatureGitHub, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Secret(åsa.ID, SecretGitHub); !errors.Is(err, ErrFeatureOff) {
		t.Fatalf("avslagen funktion: %v", err)
	}
	if _, err := f.SecretInfo(åsa.ID, SecretGitHub); err != nil {
		t.Fatal(err)
	}
	if err := f.DeleteSecret(åsa.ID, SecretGitHub); err != nil {
		t.Fatal(err)
	}
	if err := f.DeleteSecret(åsa.ID, SecretGitHub); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("ta bort två gånger: %v", err)
	}

	// Ett avstängt konto kommer inte åt något.
	if err := f.DisableAccount(f.sysop.ID, bo.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Secret(bo.ID, SecretGitHub); !errors.Is(err, ErrDisabled) {
		t.Fatalf("avstängt konto: %v", err)
	}
}

func TestSecretsWithoutVault(t *testing.T) {
	f := newFixture(t)
	f.opts.Vault = nil
	åsa, _ := f.member("Åsa")
	f.SetFeature(f.sysop.ID, åsa.ID, FeatureGitHub, true)
	if err := f.SetSecret(åsa.ID, SecretGitHub, "github_pat_x"); !errors.Is(err, ErrNoVault) {
		t.Fatalf("utan nyckelfil: %v", err)
	}
}
