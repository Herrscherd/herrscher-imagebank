package imagebank

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
)

//go:embed ui
var uiFiles embed.FS

//go:embed locales
var localeFiles embed.FS

type uiRoot struct{}

func (uiRoot) Open(name string) (fs.File, error) {
	return openUnder(uiFiles, "ui", name)
}

type localeRoot struct{}

func (localeRoot) Open(name string) (fs.File, error) {
	return openUnder(localeFiles, "locales", name)
}

func openUnder(files embed.FS, root, name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	file, err := files.Open(path.Join(root, name))
	if err != nil {
		return nil, fmt.Errorf("imagebank %s: %w", root, err)
	}
	return file, nil
}
