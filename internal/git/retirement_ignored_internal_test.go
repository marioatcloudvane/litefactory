package git

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRetirementIgnoredOutput(t *testing.T) {
	for _, tc := range []struct {
		name, entry, file        string
		directory, symlink, want bool
	}{
		{"collapsed_parent", ".aiteam/", ".aiteam/session/.claude/.cc-writes/run", false, false, true},
		{"individual_output", "app/node_modules/pkg/index.js", "app/node_modules/pkg/index.js", false, false, true},
		{"root_cache_file", ".cache/browser", ".cache/browser", false, false, true},
		{"nested_cache", "api/.cache/", "api/.cache/data", false, false, false},
		{"ordinary_claude", ".claude/", ".claude/notes", false, false, false},
		{"ordinary_aiteam", ".aiteam/", ".aiteam/notes", false, false, false},
		{"writes_outside_claude", ".cc-writes/", ".cc-writes/notes", false, false, false},
		{"similar_folder", "node_modules-backup/", "node_modules-backup/notes", false, false, false},
		{"folder_name_is_file", "node_modules", "node_modules", false, false, false},
		{"file_name_is_folder", "next-env.d.ts/", "next-env.d.ts/notes", false, false, false},
		{"empty_directory", "empty/", "empty", true, false, true},
		{"output_symlink", "next-env.d.ts", "next-env.d.ts", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, filepath.FromSlash(tc.file))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			var err error
			switch {
			case tc.directory:
				err = os.MkdirAll(path, 0700)
			case tc.symlink:
				err = os.Symlink("owner-file", path)
			default:
				err = os.WriteFile(path, []byte("content"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := retirementIgnorable(root, tc.entry)
			if err != nil || got != tc.want {
				t.Fatalf("ignorable = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}
