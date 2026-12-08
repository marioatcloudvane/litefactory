package testenv

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"sync"

	"github.com/cloudvane/litefactory/internal/store"
)

// BuildResult describes the template of a state after [Service.Build].
type BuildResult struct {
	Template string // template database name
	Hash     string // input hash of the state
	Built    bool   // false when an existing template was reused
}

// Build makes sure the template of state exists for the current input hash.
// It reuses a ready template while nothing changed and builds a new one
// otherwise, then fills the warm pool.
func (s *Service) Build(ctx context.Context, state string) (BuildResult, error) {
	return s.build(ctx, state, false)
}

// build is Build; force rebuilds the template even when it can be reused.
func (s *Service) build(ctx context.Context, state string, force bool) (BuildResult, error) {
	st, hash, err := s.loadState(state)
	if err != nil {
		return BuildResult{}, err
	}
	name := TemplateName(st.Name, hash)
	res := BuildResult{Template: name, Hash: hash}

	lock := s.stateLock(st.Name)
	lock.Lock()
	defer lock.Unlock()

	if !force {
		ok, err := s.templateReady(ctx, name)
		if err != nil {
			return BuildResult{}, err
		}
		if ok {
			return res, nil
		}
	}

	defer s.track(name)()
	if err := s.dropPooledCopies(ctx, name); err != nil {
		return BuildResult{}, err
	}
	if err := s.server.DropDatabase(ctx, name); err != nil {
		return BuildResult{}, fmt.Errorf("drop leftover template %s: %w", name, err)
	}
	if err := s.server.CreateDatabase(ctx, name, ""); err != nil {
		return BuildResult{}, fmt.Errorf("create template %s: %w", name, err)
	}
	env := append([]string{"TEST_DATABASE_URL=" + s.server.DSN(name)}, stateEnv(st, hash)...)
	if out, err := runCommand(ctx, s.opts.RepoDir, st.Seed, env, s.opts.CommandTimeout); err != nil {
		s.discardTemplate(context.WithoutCancel(ctx), name)
		return BuildResult{}, fmt.Errorf("seed state %q: %w\n%s", st.Name, err, redact(string(out), st.Tokens))
	}
	if err := s.server.TerminateConnections(ctx, name); err != nil {
		return BuildResult{}, fmt.Errorf("end sessions on template %s: %w", name, err)
	}
	if err := s.server.MarkTemplate(ctx, name); err != nil {
		return BuildResult{}, fmt.Errorf("mark template %s: %w", name, err)
	}
	s.mu.Lock()
	err = s.reg.PutTestEnvTemplate(ctx, store.TestEnvTemplate{
		Name:      name,
		Repo:      s.opts.Repo,
		State:     st.Name,
		Hash:      hash,
		Status:    TemplateReady,
		CreatedAt: s.now(),
	})
	s.mu.Unlock()
	if err != nil {
		return BuildResult{}, fmt.Errorf("record template %s: %w", name, err)
	}
	res.Built = true
	if err := s.fillPool(ctx, st, name); err != nil {
		return res, err
	}
	return res, nil
}

// loadState loads the state file and the named state and computes its hash.
func (s *Service) loadState(state string) (State, string, error) {
	f, err := LoadStateFile(s.opts.RepoDir)
	if err != nil {
		return State{}, "", err
	}
	st, err := f.State(state)
	if err != nil {
		return State{}, "", err
	}
	hash, err := StateHash(s.opts.RepoDir, s.opts.Repo, f, st)
	if err != nil {
		return State{}, "", fmt.Errorf("hash state %q: %w", state, err)
	}
	return st, hash, nil
}

// stateLock returns the mutex that serializes builds of state.
func (s *Service) stateLock(state string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.building[state]
	if !ok {
		m = &sync.Mutex{}
		s.building[state] = m
	}
	return m
}

// templateReady reports whether the registry holds name as ready and the
// server still has the database.
func (s *Service) templateReady(ctx context.Context, name string) (bool, error) {
	s.mu.Lock()
	templates, err := s.reg.TestEnvTemplates(ctx, s.opts.Repo)
	s.mu.Unlock()
	if err != nil {
		return false, fmt.Errorf("read templates: %w", err)
	}
	ready := slices.ContainsFunc(templates, func(t store.TestEnvTemplate) bool {
		return t.Name == name && t.Status == TemplateReady
	})
	if !ready {
		return false, nil
	}
	dbs, err := s.server.ListDatabases(ctx, name)
	if err != nil {
		return false, fmt.Errorf("list databases: %w", err)
	}
	return slices.Contains(dbs, name), nil
}

// dropPooledCopies removes the pooled copies of template from the registry
// and drops their databases. Leased copies stay with their holders.
func (s *Service) dropPooledCopies(ctx context.Context, template string) error {
	s.mu.Lock()
	copies, err := s.reg.TestEnvCopies(ctx, s.opts.Repo)
	var pooled []string
	if err == nil {
		for _, c := range copies {
			if c.Template != template || c.Status != CopyPooled {
				continue
			}
			if err = s.reg.DeleteTestEnvCopy(ctx, c.ID); err != nil {
				break
			}
			pooled = append(pooled, c.ID)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("release pooled copies of %s: %w", template, err)
	}
	for _, id := range pooled {
		if err := s.server.DropDatabase(ctx, id); err != nil {
			return fmt.Errorf("drop pooled copy %s: %w", id, err)
		}
	}
	return nil
}

// discardTemplate drops a template whose build failed and forgets it.
func (s *Service) discardTemplate(ctx context.Context, name string) {
	_ = s.server.DropDatabase(ctx, name)
	s.mu.Lock()
	_ = s.reg.DeleteTestEnvTemplate(ctx, name)
	s.mu.Unlock()
}

// fillPool creates copies of template until it has PoolSize pooled copies.
func (s *Service) fillPool(ctx context.Context, st State, template string) error {
	for {
		s.mu.Lock()
		copies, err := s.reg.TestEnvCopies(ctx, s.opts.Repo)
		s.mu.Unlock()
		if err != nil {
			return fmt.Errorf("read copies: %w", err)
		}
		pooled := 0
		for _, c := range copies {
			if c.Template == template && c.Status == CopyPooled {
				pooled++
			}
		}
		if pooled >= s.opts.PoolSize {
			return nil
		}
		id := newCopyID()
		if err := s.createPooled(ctx, st, template, id); err != nil {
			return err
		}
	}
}

// createPooled creates copy id of template and records it as pooled.
func (s *Service) createPooled(ctx context.Context, st State, template, id string) error {
	defer s.track(id)()
	if err := s.server.TerminateConnections(ctx, template); err != nil {
		return fmt.Errorf("end sessions on template %s: %w", template, err)
	}
	if err := s.server.CreateDatabase(ctx, id, template); err != nil {
		return fmt.Errorf("create copy of %s: %w", template, err)
	}
	s.mu.Lock()
	err := s.reg.PutTestEnvCopy(ctx, store.TestEnvCopy{
		ID:        id,
		Repo:      s.opts.Repo,
		State:     st.Name,
		Template:  template,
		Status:    CopyPooled,
		CreatedAt: s.now(),
	})
	s.mu.Unlock()
	if err != nil {
		_ = s.server.DropDatabase(context.WithoutCancel(ctx), id)
		return fmt.Errorf("record copy %s: %w", id, err)
	}
	return nil
}

// newCopyID returns a fresh copy database name: CopyPrefix and 12 random
// hex characters. crypto/rand.Read never fails on supported platforms.
func newCopyID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return CopyPrefix + hex.EncodeToString(b[:])
}
