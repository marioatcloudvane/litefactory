package testenv

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
)

// StateHash returns the input hash of state st: a sha256 hex digest over the
// repository key, the state name, the seed command and the contents of the
// migrations, the auth config and every declared input. Each field is
// length-framed, so no two different inputs hash the same concatenation.
func StateHash(repoDir, repo string, f *StateFile, st State) (string, error) {
	h := sha256.New()
	frame(h, "repo", repo)
	frame(h, "state", st.Name)
	frame(h, "seed", st.Seed)
	for _, p := range []string{f.Migrations, f.AuthConfig} {
		if p == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(repoDir, filepath.FromSlash(p))); os.IsNotExist(err) {
			continue
		}
		if err := hashPath(h, repoDir, p); err != nil {
			return "", err
		}
	}
	for _, p := range st.Inputs {
		if err := hashPath(h, repoDir, p); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// TemplateName returns the template database name of state at hash.
func TemplateName(state, hash string) string {
	if len(hash) > 16 {
		hash = hash[:16]
	}
	return TemplatePrefix + state + "_" + hash
}

// frame writes a tag and value, each prefixed with its length.
func frame(h hash.Hash, tag, value string) {
	frameBytes(h, []byte(tag))
	frameBytes(h, []byte(value))
}

func frameBytes(h hash.Hash, b []byte) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(b)))
	h.Write(n[:])
	h.Write(b)
}

// hashPath hashes the file or directory p (slash-relative to repoDir). A
// directory is walked in lexical order; each regular file contributes its
// slash-relative path and its bytes, and each symlink its path and target.
func hashPath(h hash.Hash, repoDir, p string) error {
	frame(h, "input", p)
	root := filepath.Join(repoDir, filepath.FromSlash(p))
	return filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("hash %s: %w", p, err)
		}
		rel, err := filepath.Rel(repoDir, file)
		if err != nil {
			return fmt.Errorf("hash %s: %w", p, err)
		}
		rel = filepath.ToSlash(rel)
		switch {
		case d.Type().IsRegular():
			//nolint:gosec // G304: a file below a validated relative input path of the repository checkout.
			data, err := os.ReadFile(file)
			if err != nil {
				return fmt.Errorf("hash %s: %w", p, err)
			}
			frame(h, "file", rel)
			frameBytes(h, data)
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(file)
			if err != nil {
				return fmt.Errorf("hash %s: %w", p, err)
			}
			frame(h, "link", rel)
			frameBytes(h, []byte(target))
		}
		return nil
	})
}
