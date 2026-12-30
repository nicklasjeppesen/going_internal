// Package assets serves an app's static files. It is internal: apps never use
// it.
package assets

import (
	"io/fs"
	"net/http"
	"path"
)

// Handler serves the files, as http.FileServer does, but it never shows what is
// in a folder: a folder without an index.html is 404.
func Handler(files http.FileSystem) http.Handler {
	return http.FileServer(withoutLists{files})
}

type withoutLists struct{ files http.FileSystem }

func (hidden withoutLists) Open(name string) (http.File, error) {
	file, err := hidden.files.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && info.IsDir() {
		var index http.File
		if index, err = hidden.files.Open(path.Join(name, "index.html")); err == nil {
			index.Close()
		} else {
			err = fs.ErrNotExist
		}
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}
