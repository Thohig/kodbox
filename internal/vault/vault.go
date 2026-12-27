// Package vault krypterar hemligheter som Kodbox måste kunna använda
// åt en medlem, till exempel en GitHub-token. Nyckeln ligger i en egen
// fil utanför databasen, så att en kopia av databasen inte räcker för
// att läsa dem.
//
// Det skyddar inte mot den som har root på servern: den kan läsa både
// databasen och nyckelfilen.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const keySize = 32 // AES-256

var ErrSealed = errors.New("hemligheten går inte att läsa med serverns nyckel")

type Vault struct{ aead cipher.AEAD }

// Open läser nyckelfilen, eller skapar den med en slumpad nyckel om den
// inte finns. Filen får bara läsas av ägaren.
func Open(path string) (*Vault, error) {
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, keySize)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		// O_EXCL: två som startar samtidigt får inte skriva var sin nyckel.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, fmt.Errorf("skapa nyckelfilen: %w", err)
		}
		if _, err := f.Write(key); err != nil {
			f.Close()
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if len(key) != keySize {
		return nil, fmt.Errorf("nyckelfilen %s ska vara %d byte men är %d", path, keySize, len(key))
	}
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("nyckelfilen %s får bara vara läsbar för ägaren (chmod 600)", path)
	}
	return New(key)
}

// New ger ett valv med en given nyckel på 32 byte.
func New(key []byte) (*Vault, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Vault{aead}, nil
}

// Seal krypterar text. bound binder resultatet till sitt sammanhang,
// till exempel konto och sort: det går bara att öppna med samma bound,
// så en rad i databasen kan inte flyttas till ett annat konto.
func (v *Vault) Seal(text, bound string) ([]byte, error) {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return v.aead.Seal(nonce, nonce, []byte(text), []byte(bound)), nil
}

// Unseal ger tillbaka texten, eller ErrSealed om något inte stämmer.
func (v *Vault) Unseal(sealed []byte, bound string) (string, error) {
	n := v.aead.NonceSize()
	if len(sealed) < n {
		return "", ErrSealed
	}
	text, err := v.aead.Open(nil, sealed[:n], sealed[n:], []byte(bound))
	if err != nil {
		return "", ErrSealed
	}
	return string(text), nil
}
