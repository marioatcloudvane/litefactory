package bugchecks

import (
	"slices"
	"testing"
)

func TestWithInvocationAddsEnvironmentAndWritableRootsToACopy(t *testing.T) {
	base := Isolation{WritableRoots: []string{"/cache"}, invocationEnv: []string{"A=1"}}
	got := base.WithInvocation([]string{"LF_JUNIT_XML=/out/junit.xml"}, []string{"/out"})
	if !slices.Equal(got.invocationEnv, []string{"A=1", "LF_JUNIT_XML=/out/junit.xml"}) || !slices.Equal(got.WritableRoots, []string{"/cache", "/out"}) {
		t.Fatalf("WithInvocation = %+v", got)
	}
	if !slices.Equal(base.invocationEnv, []string{"A=1"}) || !slices.Equal(base.WritableRoots, []string{"/cache"}) {
		t.Fatalf("the original changed: %+v", base)
	}
}
