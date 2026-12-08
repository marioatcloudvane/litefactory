package testenv

import (
	"context"
	"fmt"
	"os"

	"github.com/cloudvane/litefactory/internal/config"
	"github.com/cloudvane/litefactory/internal/store"
)

// Open connects to the test Postgres server named by cfg and returns a
// Service for repo checked out at repoDir, with the function that closes the
// server connection.
func Open(ctx context.Context, cfg config.TestEnv, reg Registry, repo, repoDir string) (*Service, func() error, error) {
	adminURL := os.Getenv(cfg.PostgresURLEnv)
	if adminURL == "" {
		return nil, nil, fmt.Errorf("testenv: environment variable %s holds no test Postgres server URL", cfg.PostgresURLEnv)
	}
	server, err := store.OpenPGServer(ctx, adminURL)
	if err != nil {
		return nil, nil, fmt.Errorf("testenv: %w", err)
	}
	svc := New(server, reg, Options{
		Repo:           repo,
		RepoDir:        repoDir,
		PoolSize:       cfg.PoolSize,
		DiskBoundBytes: cfg.DiskBoundBytes(),
		LeaseTTL:       cfg.LeaseTTL(),
	})
	return svc, server.Close, nil
}
