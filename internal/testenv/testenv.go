// Package testenv is the factory's test-environment service for Postgres.
//
// A repository declares named database states in a state file. The service
// builds one Postgres template database per state and input hash
// (CREATE DATABASE … TEMPLATE, the IntegreSQL pattern), keeps a warm pool of
// copies, health-checks a copy before it hands it out, and garbage-collects
// templates of old hashes and leaked copies within a disk bound.
//
// The service is stack-neutral: seeds, health checks and the optional app are
// shell commands run in the repository, and a test runner reaches its copy
// only through the descriptor's environment variables (TEST_DATABASE_URL,
// TEST_BASE_URL and LF_TESTENV_*).
//
// All SQL lives in internal/store: this package reaches Postgres through the
// [Server] interface (implemented by store.PGServer) and records templates and
// copies through the [Registry] interface (implemented by store.DB).
package testenv

import (
	"context"
	"sync"
	"time"

	"github.com/cloudvane/litefactory/internal/store"
)

// Server is the Postgres server that holds templates and copies.
// store.PGServer implements it; tests may use a fake.
type Server interface {
	// DSN returns the connection URL for database name on this server.
	DSN(name string) string
	// CreateDatabase creates name. A non-empty template copies that database
	// (CREATE DATABASE name TEMPLATE template); the caller has already ended
	// open connections to the template.
	CreateDatabase(ctx context.Context, name, template string) error
	// MarkTemplate flags name as a template database (IS_TEMPLATE true).
	MarkTemplate(ctx context.Context, name string) error
	// TerminateConnections ends every other session connected to name.
	TerminateConnections(ctx context.Context, name string) error
	// DropDatabase drops name if it exists, ending its sessions first and
	// clearing the template flag when it is set.
	DropDatabase(ctx context.Context, name string) error
	// ListDatabases returns the names of all databases starting with prefix.
	ListDatabases(ctx context.Context, prefix string) ([]string, error)
	// DatabaseSize returns the on-disk size of name in bytes.
	DatabaseSize(ctx context.Context, name string) (int64, error)
}

// Registry records templates and copies. *store.DB implements it.
type Registry interface {
	PutTestEnvTemplate(ctx context.Context, t store.TestEnvTemplate) error
	TestEnvTemplates(ctx context.Context, repo string) ([]store.TestEnvTemplate, error)
	DeleteTestEnvTemplate(ctx context.Context, name string) error
	PutTestEnvCopy(ctx context.Context, c store.TestEnvCopy) error
	TestEnvCopies(ctx context.Context, repo string) ([]store.TestEnvCopy, error)
	DeleteTestEnvCopy(ctx context.Context, id string) error
}

// Database name prefixes. Every database the service creates starts with
// one of them, so gc can tell its own databases from everything else.
const (
	TemplatePrefix = "lft_"
	CopyPrefix     = "lfc_"
)

// Copy statuses recorded in store.TestEnvCopy.Status.
const (
	CopyPooled = "pooled" // clean, in the warm pool, not handed out
	CopyLeased = "leased" // handed out to one caller
)

// Template statuses recorded in store.TestEnvTemplate.Status.
const (
	TemplateReady  = "ready"
	TemplateRepair = "repair" // health check failed after one rebuild
)

// Options configures a [Service].
type Options struct {
	// Repo identifies the repository, for example "github:owner/name". It is
	// part of every template hash, so two repositories never share a template.
	Repo string
	// RepoDir is the repository checkout that holds the state file. Seeds,
	// health checks and the app run with it as working directory.
	RepoDir string
	// PoolSize is the number of warm copies kept per template. Zero keeps none.
	PoolSize int
	// DiskBoundBytes bounds the total size of the service's databases; gc
	// drops unused copies and old templates to stay under it. Zero means no bound.
	DiskBoundBytes int64
	// LeaseTTL is how long a leased copy may stay out before gc treats it as
	// leaked. Zero means 6 hours.
	LeaseTTL time.Duration
	// CommandTimeout bounds each seed, health check and app start. Zero means 10 minutes.
	CommandTimeout time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Service builds templates and hands out copies for one repository.
// It is safe for concurrent use.
type Service struct {
	server Server
	reg    Registry
	opts   Options

	mu sync.Mutex // guards the fields below and registry read-modify-write
	// building serializes Build per state.
	building map[string]*sync.Mutex
	// apps holds the running app of each leased copy, by copy id.
	apps map[string]*runningApp
	// creating names the databases being created and not yet recorded, so
	// gc does not take them for leaked.
	creating map[string]bool
}

// New returns a Service. It does not touch the server.
func New(server Server, reg Registry, opts Options) *Service {
	if opts.LeaseTTL == 0 {
		opts.LeaseTTL = 6 * time.Hour
	}
	if opts.CommandTimeout == 0 {
		opts.CommandTimeout = 10 * time.Minute
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Service{
		server:   server,
		reg:      reg,
		opts:     opts,
		building: map[string]*sync.Mutex{},
		apps:     map[string]*runningApp{},
		creating: map[string]bool{},
	}
}

func (s *Service) now() time.Time { return s.opts.Now().UTC() }

// track marks database name as being created until the returned function runs.
func (s *Service) track(name string) func() {
	s.mu.Lock()
	s.creating[name] = true
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.creating, name)
		s.mu.Unlock()
	}
}
