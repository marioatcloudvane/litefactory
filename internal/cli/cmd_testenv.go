package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/cloudvane/litefactory/internal/store"
	"github.com/cloudvane/litefactory/internal/testenv"
)

// maxCollectInput bounds the collection JSON read from stdin.
const maxCollectInput = 64 << 20

func newTestEnvCommand(sub string) *Command {
	cmd := &Command{Name: "testenv " + sub}
	switch sub {
	case "collect":
		cmd.Usage = "testenv collect [--repo-dir DIR]"
		cmd.Short = "Resolve the named state of each collected test"
		cmd.Long = "Reads {\"tests\":[{\"id\":...,\"state\":...}]} on stdin and prints the state each\ntest runs in, with warnings, as JSON. Fails naming every test the state file\ndoes not allow."
		cmd.New = func(fs *flag.FlagSet) Handler {
			repoDir := fs.String("repo-dir", ".", "repository checkout holding "+testenv.StateFilePath)
			return func(_ context.Context, env *Env, _ []string) error {
				return runTestEnvCollect(env, *repoDir)
			}
		}
	case "request":
		cmd.Usage = "testenv request --state STATE [--repo-dir DIR] [--repo ID] [--env]"
		cmd.Short = "Hand out a clean copy of a named state and print its descriptor"
		cmd.Long = "Prints the descriptor as JSON, without token values. --env prints the\ncopy's environment instead, one NAME=VALUE per line, token values included."
		cmd.New = func(fs *flag.FlagSet) Handler {
			state := fs.String("state", "", "named state to copy")
			repoDir := fs.String("repo-dir", ".", "repository checkout holding "+testenv.StateFilePath)
			repo := fs.String("repo", "", "repository identity; default derives from --repo-dir")
			asEnv := fs.Bool("env", false, "print NAME=VALUE environment lines instead of JSON")
			return func(ctx context.Context, env *Env, _ []string) error {
				if *state == "" {
					return Usagef(cmd, "--state is required")
				}
				return withTestEnvService(ctx, *repoDir, *repo, func(s *testenv.Service) error {
					d, err := s.Request(ctx, *state, testenv.RequestOptions{})
					if err != nil {
						return err
					}
					if *asEnv {
						_, err := fmt.Fprintln(env.Stdout, strings.Join(d.Env(), "\n"))
						return err
					}
					return writeJSON(env, d)
				})
			}
		}
	case "release":
		cmd.Usage = "testenv release --id ID [--dirty] [--repo-dir DIR] [--repo ID]"
		cmd.Short = "Return a copy handed out by testenv request"
		cmd.New = func(fs *flag.FlagSet) Handler {
			id := fs.String("id", "", "copy id from the descriptor")
			dirty := fs.Bool("dirty", false, "drop the copy instead of returning it to the pool")
			repoDir := fs.String("repo-dir", ".", "repository checkout holding "+testenv.StateFilePath)
			repo := fs.String("repo", "", "repository identity; default derives from --repo-dir")
			return func(ctx context.Context, _ *Env, _ []string) error {
				if *id == "" {
					return Usagef(cmd, "--id is required")
				}
				return withTestEnvService(ctx, *repoDir, *repo, func(s *testenv.Service) error {
					return s.Release(ctx, *id, *dirty)
				})
			}
		}
	}
	return cmd
}

type collectInput struct {
	Tests []testenv.CollectedTest `json:"tests"`
}

func runTestEnvCollect(env *Env, repoDir string) error {
	raw, err := io.ReadAll(io.LimitReader(env.Stdin, maxCollectInput+1))
	if err != nil {
		return fmt.Errorf("read collection: %w", err)
	}
	if len(raw) > maxCollectInput {
		return fmt.Errorf("collection input exceeds %d bytes", maxCollectInput)
	}
	var in collectInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return fmt.Errorf("decode collection: %w", err)
	}
	f, err := testenv.LoadStateFileIfPresent(repoDir)
	if err != nil {
		return err
	}
	res, err := testenv.Collect(f, in.Tests)
	if err != nil {
		return err
	}
	return writeJSON(env, res)
}

// withTestEnvService opens the configured test Postgres server and the
// registry, runs fn with a Service for the repository and closes both.
func withTestEnvService(ctx context.Context, repoDir, repo string, fn func(*testenv.Service) error) (err error) {
	absDir, err := filepath.Abs(repoDir)
	if err != nil {
		return fmt.Errorf("repo dir: %w", err)
	}
	if repo == "" {
		repo = "dir:" + absDir
	}
	rt, err := openRepoRuntime(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rt.close()) }()
	cfg := rt.cfg.TestEnv
	adminURL := os.Getenv(cfg.PostgresURLEnv)
	if adminURL == "" {
		return Preconditionf("test environment not configured: %s is unset", cfg.PostgresURLEnv)
	}
	pg, err := store.OpenPGServer(ctx, adminURL)
	if err != nil {
		return Precondition(fmt.Errorf("test environment not configured: %w", err))
	}
	defer func() { err = errors.Join(err, pg.Close()) }()
	s := testenv.New(pg, rt.db, testenv.Options{
		Repo:           repo,
		RepoDir:        absDir,
		PoolSize:       cfg.PoolSize,
		DiskBoundBytes: cfg.DiskBoundBytes(),
		LeaseTTL:       cfg.LeaseTTL(),
	})
	return fn(s)
}
