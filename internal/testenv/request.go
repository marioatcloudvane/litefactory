package testenv

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cloudvane/litefactory/internal/store"
)

// RequestOptions tunes one [Service.Request].
type RequestOptions struct {
	// PerTest drops the copy on release instead of returning it to the pool.
	PerTest bool
}

// Request hands out a clean, health-checked copy of state's template, with a
// running app when the state declares one. Every caller gets its own copy.
// When a health check fails the template is rebuilt once; if the check still
// fails, Request hands out nothing, marks the template for repair and returns
// a *RepairError. A template marked for repair is not ready, so Build
// rebuilds it before the next hand-out.
func (s *Service) Request(ctx context.Context, state string, opts RequestOptions) (*Descriptor, error) {
	res, err := s.Build(ctx, state)
	if err != nil {
		return nil, err
	}
	st, _, err := s.loadState(state)
	if err != nil {
		return nil, err
	}

	d, fail, err := s.handOut(ctx, st, res, opts)
	if err != nil || fail == nil {
		return d, err
	}
	if res, err = s.build(ctx, state, true); err != nil {
		return nil, err
	}
	d, fail, err = s.handOut(ctx, st, res, opts)
	if err != nil || fail == nil {
		return d, err
	}
	if err := s.markRepair(ctx, st, res); err != nil {
		return nil, err
	}
	return nil, &RepairError{State: st.Name, Template: res.Template, Check: fail.Check, Output: fail.Output}
}

// handOut tops up the pool, leases a copy of res.Template, starts the app and
// runs the health checks. On a health failure it stops the app, drops the
// copy and returns the failure; on any other error it cleans up the same way.
func (s *Service) handOut(ctx context.Context, st State, res BuildResult, opts RequestOptions) (*Descriptor, *HealthFailure, error) {
	if err := s.fillPool(ctx, st, res.Template); err != nil {
		return nil, nil, err
	}
	c, err := s.lease(ctx, st, res.Template, opts.PerTest)
	if err != nil {
		return nil, nil, err
	}
	d := &Descriptor{
		ID:       c.ID,
		State:    st.Name,
		Hash:     res.Hash,
		Template: res.Template,
		DSN:      s.server.DSN(c.ID),
		Tokens:   st.Tokens,
	}
	if st.App != nil {
		app, err := s.startApp(ctx, st, res.Hash, d)
		if err != nil {
			return nil, nil, errors.Join(err, s.discard(ctx, c.ID))
		}
		s.mu.Lock()
		s.apps[c.ID] = app
		s.mu.Unlock()
	}
	if fail := s.checkHealth(ctx, st, res.Hash, d); fail != nil {
		if err := s.discard(ctx, c.ID); err != nil {
			return nil, nil, err
		}
		return nil, fail, nil
	}
	return d, nil, nil
}

// lease marks one pooled copy of template as leased, or creates a new leased
// copy when the pool is empty. Selection and marking happen under s.mu, so
// concurrent callers never get the same copy.
func (s *Service) lease(ctx context.Context, st State, template string, perTest bool) (store.TestEnvCopy, error) {
	s.mu.Lock()
	c, ok, err := s.leasePooled(ctx, template, perTest)
	s.mu.Unlock()
	if err != nil || ok {
		return c, err
	}
	id := newCopyID()
	defer s.track(id)()
	if err := s.server.TerminateConnections(ctx, template); err != nil {
		return store.TestEnvCopy{}, fmt.Errorf("testenv: end sessions on template %s: %w", template, err)
	}
	if err := s.server.CreateDatabase(ctx, id, template); err != nil {
		return store.TestEnvCopy{}, fmt.Errorf("testenv: create copy of %s: %w", template, err)
	}
	now := s.now()
	c = store.TestEnvCopy{
		ID: id, Repo: s.opts.Repo, State: st.Name, Template: template,
		Status: CopyLeased, PerTest: perTest, CreatedAt: now, LeasedAt: now,
	}
	s.mu.Lock()
	err = s.reg.PutTestEnvCopy(ctx, c)
	s.mu.Unlock()
	if err != nil {
		return store.TestEnvCopy{}, errors.Join(fmt.Errorf("testenv: record copy %s: %w", id, err),
			s.server.DropDatabase(context.WithoutCancel(ctx), id))
	}
	return c, nil
}

// leasePooled marks one pooled copy of template as leased. The caller holds s.mu.
func (s *Service) leasePooled(ctx context.Context, template string, perTest bool) (store.TestEnvCopy, bool, error) {
	copies, err := s.reg.TestEnvCopies(ctx, s.opts.Repo)
	if err != nil {
		return store.TestEnvCopy{}, false, fmt.Errorf("testenv: read copies: %w", err)
	}
	for _, c := range copies {
		if c.Template != template || c.Status != CopyPooled {
			continue
		}
		c.Status, c.LeasedAt, c.PerTest = CopyLeased, s.now(), perTest
		if err := s.reg.PutTestEnvCopy(ctx, c); err != nil {
			return store.TestEnvCopy{}, false, fmt.Errorf("testenv: lease copy %s: %w", c.ID, err)
		}
		return c, true, nil
	}
	return store.TestEnvCopy{}, false, nil
}

// Release returns copy id. A dirty or per-test copy is dropped and the pool
// refilled with a clean copy; otherwise the copy goes back to the pool.
// A dirty copy is never handed out again.
func (s *Service) Release(ctx context.Context, id string, dirty bool) error {
	s.stopApp(id)
	s.mu.Lock()
	c, ok, err := s.copyRecord(ctx, id)
	if err == nil && ok && !dirty && !c.PerTest {
		c.Status, c.LeasedAt, c.PerTest = CopyPooled, time.Time{}, false
		err = s.reg.PutTestEnvCopy(ctx, c)
		if err != nil {
			err = fmt.Errorf("testenv: return copy %s: %w", id, err)
		}
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("testenv: unknown copy %q", id)
	}
	if err := s.dropCopy(ctx, id); err != nil {
		return err
	}
	t, ok, err := s.template(ctx, c.Template)
	if err != nil || !ok || t.Status != TemplateReady {
		return err
	}
	st, _, err := s.loadState(c.State)
	if err != nil {
		return err
	}
	return s.fillPool(ctx, st, c.Template)
}

// discard stops the app of copy id and drops the copy and its record. It
// runs even when ctx has ended, so a failed hand-out leaves nothing behind.
func (s *Service) discard(ctx context.Context, id string) error {
	s.stopApp(id)
	return s.dropCopy(context.WithoutCancel(ctx), id)
}

// dropCopy drops copy id's database and its record.
func (s *Service) dropCopy(ctx context.Context, id string) error {
	if err := s.server.DropDatabase(ctx, id); err != nil {
		return fmt.Errorf("testenv: drop copy %s: %w", id, err)
	}
	s.mu.Lock()
	err := s.reg.DeleteTestEnvCopy(ctx, id)
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("testenv: forget copy %s: %w", id, err)
	}
	return nil
}

// stopApp stops and forgets the app of copy id, if one is running.
func (s *Service) stopApp(id string) {
	s.mu.Lock()
	app := s.apps[id]
	delete(s.apps, id)
	s.mu.Unlock()
	if app != nil {
		app.stop()
	}
}

// markRepair records res.Template as needing repair.
func (s *Service) markRepair(ctx context.Context, st State, res BuildResult) error {
	t, ok, err := s.template(ctx, res.Template)
	if err != nil {
		return err
	}
	if !ok {
		t = store.TestEnvTemplate{Name: res.Template, Repo: s.opts.Repo, State: st.Name, Hash: res.Hash, CreatedAt: s.now()}
	}
	t.Status = TemplateRepair
	s.mu.Lock()
	err = s.reg.PutTestEnvTemplate(ctx, t)
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("testenv: mark template %s for repair: %w", res.Template, err)
	}
	return nil
}

// template returns the registry record of template name.
func (s *Service) template(ctx context.Context, name string) (store.TestEnvTemplate, bool, error) {
	s.mu.Lock()
	ts, err := s.reg.TestEnvTemplates(ctx, s.opts.Repo)
	s.mu.Unlock()
	if err != nil {
		return store.TestEnvTemplate{}, false, fmt.Errorf("testenv: read templates: %w", err)
	}
	for _, t := range ts {
		if t.Name == name {
			return t, true, nil
		}
	}
	return store.TestEnvTemplate{}, false, nil
}

// copyRecord returns the registry record of copy id. The caller holds s.mu.
func (s *Service) copyRecord(ctx context.Context, id string) (store.TestEnvCopy, bool, error) {
	cs, err := s.reg.TestEnvCopies(ctx, s.opts.Repo)
	if err != nil {
		return store.TestEnvCopy{}, false, fmt.Errorf("testenv: read copies: %w", err)
	}
	for _, c := range cs {
		if c.ID == id {
			return c, true, nil
		}
	}
	return store.TestEnvCopy{}, false, nil
}
