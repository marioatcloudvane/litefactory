package config

import (
	"fmt"
	"regexp"
	"time"
)

// Defaults and ranges of the test_env section.
const (
	DefaultTestEnvPostgresURLEnv  = "LF_TESTENV_POSTGRES_URL"
	DefaultTestEnvPoolSize        = 2
	DefaultTestEnvDiskBoundMB     = 10240
	DefaultTestEnvLeaseTTLMinutes = 360

	MinTestEnvPoolSize        = 0
	MaxTestEnvPoolSize        = 32
	MinTestEnvDiskBoundMB     = 0
	MaxTestEnvDiskBoundMB     = 10000000
	MinTestEnvLeaseTTLMinutes = 1
	MaxTestEnvLeaseTTLMinutes = 10080
)

var envVarName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// TestEnv configures the test-environment service: Postgres template
// databases and warm copies on a dedicated test server.
type TestEnv struct {
	// PostgresURLEnv names the environment variable holding the admin URL of
	// the dedicated test Postgres server. The URL itself never lives here.
	PostgresURLEnv string `yaml:"postgres_url_env"`
	// PoolSize is the number of warm copies kept per template; 0 keeps none.
	PoolSize int `yaml:"pool_size"`
	// DiskBoundMB bounds the total size of the service's databases, in MiB;
	// 0 means no bound.
	DiskBoundMB int `yaml:"disk_bound_mb"`
	// LeaseTTLMinutes is how long a leased copy may stay out before garbage
	// collection treats it as leaked.
	LeaseTTLMinutes int `yaml:"lease_ttl_minutes"`
}

// DefaultTestEnv returns the test_env defaults.
func DefaultTestEnv() TestEnv {
	return TestEnv{
		PostgresURLEnv:  DefaultTestEnvPostgresURLEnv,
		PoolSize:        DefaultTestEnvPoolSize,
		DiskBoundMB:     DefaultTestEnvDiskBoundMB,
		LeaseTTLMinutes: DefaultTestEnvLeaseTTLMinutes,
	}
}

// DiskBoundBytes is the disk bound in bytes; 0 means no bound.
func (t TestEnv) DiskBoundBytes() int64 {
	if t.DiskBoundMB <= 0 {
		return 0
	}
	return int64(t.DiskBoundMB) << 20
}

// LeaseTTL is how long a leased copy may stay out.
func (t TestEnv) LeaseTTL() time.Duration {
	return time.Duration(t.LeaseTTLMinutes) * time.Minute
}

func (t TestEnv) validate() []error {
	var errs []error
	if !envVarName.MatchString(t.PostgresURLEnv) {
		errs = append(errs, fmt.Errorf("test_env.postgres_url_env: %q is not an environment variable name (A-Z, 0-9 and _, not starting with a digit)", t.PostgresURLEnv))
	}
	if t.PoolSize < MinTestEnvPoolSize || t.PoolSize > MaxTestEnvPoolSize {
		errs = append(errs, fmt.Errorf("test_env.pool_size: %d is out of range; must be between %d and %d", t.PoolSize, MinTestEnvPoolSize, MaxTestEnvPoolSize))
	}
	if t.DiskBoundMB < MinTestEnvDiskBoundMB || t.DiskBoundMB > MaxTestEnvDiskBoundMB {
		errs = append(errs, fmt.Errorf("test_env.disk_bound_mb: %d is out of range; must be between %d and %d", t.DiskBoundMB, MinTestEnvDiskBoundMB, MaxTestEnvDiskBoundMB))
	}
	if t.LeaseTTLMinutes < MinTestEnvLeaseTTLMinutes || t.LeaseTTLMinutes > MaxTestEnvLeaseTTLMinutes {
		errs = append(errs, fmt.Errorf("test_env.lease_ttl_minutes: %d is out of range; must be between %d and %d", t.LeaseTTLMinutes, MinTestEnvLeaseTTLMinutes, MaxTestEnvLeaseTTLMinutes))
	}
	return errs
}
