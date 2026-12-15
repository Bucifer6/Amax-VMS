package main

import (
	"errors"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// checkFolderPath refuses a folder's path that is not a full, clean
// path, or that holds a control character, such as a line break, which
// would let a path written into the service's definition add lines of
// its own.
func checkFolderPath(dir string) error {
	if !utf8.ValidString(dir) {
		return errors.New("its path is not valid text")
	}
	if hasControl(dir) {
		return errors.New("its path holds a control character, such as a line break")
	}
	if !filepath.IsAbs(dir) {
		return errors.New("its path is not a full path")
	}
	if filepath.Clean(dir) != dir {
		return errors.New("its path is not in its simplest form (it has .. or doubled separators)")
	}
	return nil
}

// hasControl reports whether s holds a control character.
func hasControl(s string) bool { return strings.ContainsFunc(s, unicode.IsControl) }
