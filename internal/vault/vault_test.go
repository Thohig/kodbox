package vault

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSealAndUnseal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "secret.key")
	v, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 || info.Size() != 32 {
		t.Fatalf("nyckelfilen: %v, %d byte", info.Mode().Perm(), info.Size())
	}
	a, _ := v.Seal("ghp_hemlig åäö", "1/github")
	b, _ := v.Seal("ghp_hemlig åäö", "1/github")
	if bytes.Equal(a, b) || bytes.Contains(a, []byte("hemlig")) {
		t.Fatal("samma text ska ge olika resultat, och texten får inte synas")
	}
	if text, err := v.Unseal(a, "1/github"); err != nil || text != "ghp_hemlig åäö" {
		t.Fatalf("öppna: %q, %v", text, err)
	}
	// Fel konto, ändrad text och för kort text går inte att öppna.
	if _, err := v.Unseal(a, "2/github"); err != ErrSealed {
		t.Fatalf("annat konto: %v", err)
	}
	a[len(a)-1] ^= 1
	if _, err := v.Unseal(a, "1/github"); err != ErrSealed {
		t.Fatalf("ändrad: %v", err)
	}
	if _, err := v.Unseal([]byte("x"), "1/github"); err != ErrSealed {
		t.Fatalf("kort: %v", err)
	}

	// Samma fil ger samma nyckel nästa gång. En annan nyckel öppnar inget.
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := again.Unseal(b, "1/github"); text != "ghp_hemlig åäö" {
		t.Fatal("nyckeln ändrades mellan starterna")
	}
	other, _ := Open(filepath.Join(t.TempDir(), "annan.key"))
	if _, err := other.Unseal(b, "1/github"); err != ErrSealed {
		t.Fatalf("annan nyckel: %v", err)
	}
}

func TestOpenRefusesBadKeyFiles(t *testing.T) {
	dir := t.TempDir()
	short := filepath.Join(dir, "kort.key")
	os.WriteFile(short, []byte("för kort"), 0o600)
	if _, err := Open(short); err == nil {
		t.Fatal("en för kort nyckel godtogs")
	}
	open := filepath.Join(dir, "öppen.key")
	os.WriteFile(open, make([]byte, 32), 0o644)
	if _, err := Open(open); err == nil {
		t.Fatal("en nyckelfil som alla kan läsa godtogs")
	}
}
