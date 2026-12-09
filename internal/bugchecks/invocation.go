package bugchecks

import "slices"

// WithInvocation returns a copy whose commands also receive env, factory
// NAME=value pairs that no recipe can name, and may also write the writable
// directories. Both are factory data for one invocation, such as where a test
// report goes; they never come from recipe or agent input.
func (p Isolation) WithInvocation(env []string, writable []string) Isolation {
	p.invocationEnv = append(slices.Clone(p.invocationEnv), env...)
	p.WritableRoots = append(slices.Clone(p.WritableRoots), writable...)
	return p
}
