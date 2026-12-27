package main

import (
	"embed"
	"io/fs"
)

// Lektionerna ligger som vanliga filer i exempel/. De i Go kompileras
// och testas tillsammans med resten av Kodbox.
//
//go:embed exempel/go-grunder/*.go exempel/go-grunder/*.md exempel/python-grunder/*.py exempel/python-grunder/*.md
var lessons embed.FS

// lessonFiles är filerna i en av mapparna i exempel/.
func lessonFiles(name string) map[string]string {
	files := map[string]string{}
	dir, err := fs.Sub(lessons, "exempel/"+name)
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

// goExampleFiles är projektet go-grunder. En go.mod kan inte ligga i
// mappen, för då skulle den inte höra till Kodbox egen kod.
func goExampleFiles(string) map[string]string {
	files := lessonFiles("go-grunder")
	files["go.mod"] = "module go-grunder\n\ngo 1.21\n"
	return files
}

func pythonExampleFiles(string) map[string]string { return lessonFiles("python-grunder") }
