package turn

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/testutil"
)

// Keep the broker's home short while resolving advisory evidence outside the
// platform's denied temporary roots.
func advisoryTestHome(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	operatorHome, err := os.MkdirTemp(cwd, ".advisory-operator-home-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(operatorHome) })
	// Check sandboxes may deny the real operator's private directories.
	// Keep the fixture's deny roots independent of that external state.
	t.Setenv("HOME", operatorHome)
	evidence, err := os.MkdirTemp(cwd, ".advisory-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.MkdirTemp(testutil.ShortTempRoot(), "lfa-")
	if err != nil {
		t.Fatal(err)
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Remove(home + "-advisory")
		_ = os.RemoveAll(home)
		_ = os.RemoveAll(evidence)
	})
	if err = os.Symlink(evidence, home+"-advisory"); err != nil {
		t.Fatal(err)
	}
	return home
}

func advisoryTestPaths(t *testing.T) config.Paths {
	t.Helper()
	return config.NewPaths(advisoryTestHome(t))
}
