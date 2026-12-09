package testenv

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// DefaultLegacyState is the state undeclared tests run in before adoption
// when the state file names no legacy state and declares this one.
const DefaultLegacyState = "initialized"

// Adopted reports whether the repository at repoDir has adopted named
// states: its state file exists, is valid and sets adopted: true. A missing
// state file means not adopted; an invalid one is an error.
func Adopted(repoDir string) (bool, error) {
	f, err := LoadStateFileIfPresent(repoDir)
	if err != nil || f == nil {
		return false, err
	}
	return f.Adopted, nil
}

// LoadStateFileIfPresent loads the state file of the checkout at repoDir,
// returning nil and no error when the repository has none.
func LoadStateFileIfPresent(repoDir string) (*StateFile, error) {
	_, err := os.Stat(filepath.Join(repoDir, filepath.FromSlash(StateFilePath)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("stat state file: %w", err)
	}
	return LoadStateFile(repoDir)
}

// LegacyState returns the state undeclared tests run in before adoption:
// the file's legacy state, else [DefaultLegacyState] when declared, else "".
// An empty result means undeclared tests run as before, without a copy.
func (f *StateFile) LegacyState() string {
	if f == nil {
		return ""
	}
	if f.Legacy != "" {
		return f.Legacy
	}
	if _, ok := f.States[DefaultLegacyState]; ok {
		return DefaultLegacyState
	}
	return ""
}
