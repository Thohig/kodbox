package main

import (
	"embed"
	"io/fs"
)

// Lektionerna ligger som vanlig kod i exempel/go-grunder, så att de
// kompileras och testas tillsammans med resten av Kodbox.
//
//go:embed exempel/go-grunder
var goLessons embed.FS

// goExampleFiles är projektet go-grunder: grunderna i Go, en lektion
// per fil.
func goExampleFiles(string) map[string]string {
	files := map[string]string{"go.mod": "module go-grunder\n\ngo 1.21\n"}
	dir, err := fs.Sub(goLessons, "exempel/go-grunder")
	if err != nil {
		panic(err) // mappen är inbyggd i programmet
	}
	names, _ := fs.Glob(dir, "*")
	for _, name := range names {
		data, err := fs.ReadFile(dir, name)
		if err != nil {
			panic(err)
		}
		files[name] = string(data)
	}
	return files
}
