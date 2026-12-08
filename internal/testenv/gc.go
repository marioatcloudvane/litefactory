package testenv

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/cloudvane/litefactory/internal/store"
)

// GCReport describes one garbage collection.
type GCReport struct {
	DroppedTemplates []string
	DroppedCopies    []string
	// BytesBefore and BytesAfter are the total size of every database with
	// TemplatePrefix or CopyPrefix on the server, before and after.
	BytesBefore, BytesAfter int64
	BoundBytes              int64 // 0 means no bound
	// OverBound is set when the bound is still exceeded after gc, because
	// current templates and leased copies are never dropped for size.
	OverBound bool
}

// GC drops the templates of this repository whose hash is no longer current
// with their pooled copies, copies leased longer than the lease TTL, databases
// on the server that no record names and records whose database is gone.
// Then, while the total size is above the disk bound, it drops this
// repository's pooled copies, oldest first.
func (s *Service) GC(ctx context.Context) (GCReport, error) {
	rep := GCReport{BoundBytes: s.opts.DiskBoundBytes}
	sizes, err := s.databaseSizes(ctx)
	if err != nil {
		return rep, err
	}
	rep.BytesBefore = total(sizes)
	err = s.gc(ctx, &rep)
	slices.Sort(rep.DroppedTemplates)
	slices.Sort(rep.DroppedCopies)
	if err != nil {
		return rep, err
	}
	sizes, err = s.databaseSizes(ctx)
	if err != nil {
		return rep, err
	}
	rep.BytesAfter = total(sizes)
	rep.OverBound = rep.BoundBytes > 0 && rep.BytesAfter > rep.BoundBytes
	return rep, nil
}

func (s *Service) gc(ctx context.Context, rep *GCReport) error {
	current, err := s.currentTemplates()
	if err != nil {
		return err
	}

	// Templates of old hashes, with their pooled copies.
	s.mu.Lock()
	templates, err := s.reg.TestEnvTemplates(ctx, s.opts.Repo)
	var stale []string
	if err == nil {
		for _, t := range templates {
			if current[t.Name] {
				continue
			}
			if err = s.reg.DeleteTestEnvTemplate(ctx, t.Name); err != nil {
				break
			}
			stale = append(stale, t.Name)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("testenv: forget old templates: %w", err)
	}
	for _, name := range stale {
		if err := s.dropCopies(ctx, rep, func(c store.TestEnvCopy) bool {
			return c.Template == name && c.Status == CopyPooled
		}); err != nil {
			return err
		}
		if err := s.server.DropDatabase(ctx, name); err != nil {
			return fmt.Errorf("testenv: drop old template %s: %w", name, err)
		}
		rep.DroppedTemplates = append(rep.DroppedTemplates, name)
	}

	// Leaked copies: leased for longer than the lease TTL.
	now := s.now()
	if err := s.dropCopies(ctx, rep, func(c store.TestEnvCopy) bool {
		return c.Status == CopyLeased && now.Sub(c.LeasedAt) > s.opts.LeaseTTL
	}); err != nil {
		return err
	}

	if err := s.reconcile(ctx, rep, current); err != nil {
		return err
	}
	return s.enforceBound(ctx, rep)
}

// currentTemplates returns the template names of every state at its current
// hash. A repository without a state file has none.
func (s *Service) currentTemplates() (map[string]bool, error) {
	f, err := LoadStateFile(s.opts.RepoDir)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("testenv: %w", err)
	}
	current := make(map[string]bool, len(f.States))
	for name, st := range f.States {
		st.Name = name
		hash, err := StateHash(s.opts.RepoDir, s.opts.Repo, f, st)
		if err != nil {
			return nil, fmt.Errorf("testenv: hash state %q: %w", name, err)
		}
		current[TemplateName(name, hash)] = true
	}
	return current, nil
}

// dropCopies forgets this repository's copies that match and drops their
// databases. Records are removed under s.mu first, so a copy gc takes is
// never leased at the same time.
func (s *Service) dropCopies(ctx context.Context, rep *GCReport, match func(store.TestEnvCopy) bool) error {
	s.mu.Lock()
	copies, err := s.reg.TestEnvCopies(ctx, s.opts.Repo)
	var taken []string
	if err == nil {
		for _, c := range copies {
			if !match(c) {
				continue
			}
			if err = s.reg.DeleteTestEnvCopy(ctx, c.ID); err != nil {
				break
			}
			taken = append(taken, c.ID)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("testenv: forget copies: %w", err)
	}
	for _, id := range taken {
		s.stopApp(id)
		if err := s.server.DropDatabase(ctx, id); err != nil {
			return fmt.Errorf("testenv: drop copy %s: %w", id, err)
		}
		rep.DroppedCopies = append(rep.DroppedCopies, id)
	}
	return nil
}

// reconcile drops prefixed databases that no record of any repository names,
// except this repository's current templates and the databases this service
// is creating, and deletes records whose database is gone.
func (s *Service) reconcile(ctx context.Context, rep *GCReport, current map[string]bool) error {
	before, err := s.listDatabases(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	templates, err := s.reg.TestEnvTemplates(ctx, "")
	var copies []store.TestEnvCopy
	if err == nil {
		copies, err = s.reg.TestEnvCopies(ctx, "")
	}
	creating := maps.Clone(s.creating)
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("testenv: read registry: %w", err)
	}
	recorded := map[string]bool{}
	for _, t := range templates {
		recorded[t.Name] = true
	}
	for _, c := range copies {
		recorded[c.ID] = true
	}
	for _, name := range before {
		if recorded[name] || current[name] || creating[name] {
			continue
		}
		if err := s.server.DropDatabase(ctx, name); err != nil {
			return fmt.Errorf("testenv: drop unrecorded database %s: %w", name, err)
		}
		if strings.HasPrefix(name, TemplatePrefix) {
			rep.DroppedTemplates = append(rep.DroppedTemplates, name)
		} else {
			rep.DroppedCopies = append(rep.DroppedCopies, name)
		}
	}

	// Listed after the registry read: a record read above whose database is
	// absent now has really lost it.
	after, err := s.listDatabases(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range templates {
		if !slices.Contains(after, t.Name) {
			if err := s.reg.DeleteTestEnvTemplate(ctx, t.Name); err != nil {
				return fmt.Errorf("testenv: forget missing template %s: %w", t.Name, err)
			}
		}
	}
	for _, c := range copies {
		if !slices.Contains(after, c.ID) {
			if err := s.reg.DeleteTestEnvCopy(ctx, c.ID); err != nil {
				return fmt.Errorf("testenv: forget missing copy %s: %w", c.ID, err)
			}
		}
	}
	return nil
}

// enforceBound drops this repository's pooled copies, oldest first, while
// the total size is above the disk bound.
func (s *Service) enforceBound(ctx context.Context, rep *GCReport) error {
	if s.opts.DiskBoundBytes <= 0 {
		return nil
	}
	sizes, err := s.databaseSizes(ctx)
	if err != nil {
		return err
	}
	used := total(sizes)
	if used <= s.opts.DiskBoundBytes {
		return nil
	}
	s.mu.Lock()
	copies, err := s.reg.TestEnvCopies(ctx, s.opts.Repo)
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("testenv: read copies: %w", err)
	}
	slices.SortFunc(copies, func(a, b store.TestEnvCopy) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	for _, c := range copies {
		if used <= s.opts.DiskBoundBytes {
			break
		}
		if c.Status != CopyPooled {
			continue
		}
		dropped := len(rep.DroppedCopies)
		if err := s.dropCopies(ctx, rep, func(x store.TestEnvCopy) bool {
			return x.ID == c.ID && x.Status == CopyPooled
		}); err != nil {
			return err
		}
		if len(rep.DroppedCopies) > dropped {
			used -= sizes[c.ID]
		}
	}
	return nil
}

// listDatabases returns the server's databases with TemplatePrefix or CopyPrefix.
func (s *Service) listDatabases(ctx context.Context) ([]string, error) {
	var names []string
	for _, prefix := range []string{TemplatePrefix, CopyPrefix} {
		dbs, err := s.server.ListDatabases(ctx, prefix)
		if err != nil {
			return nil, fmt.Errorf("testenv: list databases: %w", err)
		}
		names = append(names, dbs...)
	}
	return names, nil
}

// databaseSizes returns the size of every database listDatabases returns.
func (s *Service) databaseSizes(ctx context.Context) (map[string]int64, error) {
	names, err := s.listDatabases(ctx)
	if err != nil {
		return nil, err
	}
	sizes := make(map[string]int64, len(names))
	for _, name := range names {
		size, err := s.server.DatabaseSize(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("testenv: size of %s: %w", name, err)
		}
		sizes[name] = size
	}
	return sizes, nil
}

func total(sizes map[string]int64) int64 {
	var n int64
	for _, size := range sizes {
		n += size
	}
	return n
}
