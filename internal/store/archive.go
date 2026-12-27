package store

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ArchiveDir skriver mappen dir som en tar.gz-fil. Saknas mappen blir
// arkivet tomt. Används för projektens Git-arkiv, som inte ligger i
// databasen.
//
// Det går bra medan servern kör. I varje Git-arkiv läses grenarnas
// pekare före objekten: git skriver objekten först och pekarna sist, så
// allt en pekare i kopian visar på finns också med i kopian.
func ArchiveDir(dir, dest string) (err error) {
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("%s finns redan", dest)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := file.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(dest)
		}
	}()
	zip := gzip.NewWriter(file)
	out := tar.NewWriter(zip)

	var paths []string
	walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // mappen saknas, eller en fil försvann under tiden
			}
			return err
		}
		if d.Type().IsRegular() {
			paths = append(paths, path)
		}
		return nil
	})
	if walkErr != nil {
		return walkErr
	}
	sort.SliceStable(paths, func(i, j int) bool {
		return isObject(dir, paths[i]) != isObject(dir, paths[j]) && isObject(dir, paths[j])
	})

	for _, path := range paths {
		if err := addFile(out, dir, path); err != nil {
			return err
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	return zip.Close()
}

// isObject säger om filen ligger under objects/ i ett Git-arkiv.
func isObject(dir, path string) bool {
	rel, _ := filepath.Rel(dir, path)
	parts := strings.Split(filepath.ToSlash(rel), "/")
	return len(parts) > 1 && parts[1] == "objects"
}

func addFile(out *tar.Writer, dir, path string) error {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // git har städat bort den
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(filepath.Dir(dir), path)
	if err != nil {
		return err
	}
	header := &tar.Header{Name: filepath.ToSlash(rel), Mode: 0o600, Size: info.Size(), ModTime: info.ModTime()}
	if err := out.WriteHeader(header); err != nil {
		return err
	}
	// Exakt så många byte som rubriken säger, även om filen växer.
	_, err = io.CopyN(out, file, info.Size())
	return err
}

// Prune tar bort Kodbox egna backupfiler i dir som är äldre än keep.
// Bara filer med Kodbox namn på backuper rörs. Svaret är hur många som
// togs bort.
func Prune(dir string, keep time.Duration, now time.Time) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(name, BackupPrefix) {
			continue
		}
		stamp := strings.TrimPrefix(name, BackupPrefix)
		if len(stamp) < len(BackupStamp) {
			continue
		}
		at, err := time.ParseInLocation(BackupStamp, stamp[:len(BackupStamp)], now.Location())
		if err != nil || now.Sub(at) <= keep {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// Namnen på backupfilerna: kodbox-ÅÅÅÅMMDD-TTMMSS.db och
// kodbox-ÅÅÅÅMMDD-TTMMSS-projects.tar.gz.
const (
	BackupPrefix = "kodbox-"
	BackupStamp  = "20060102-150405"
)
