package testenv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudvane/litefactory/internal/store"
)

// TestTP006_ParallelRequestsGetIsolatedCopies covers AC-002: eight parallel
// requests get eight different copies, and a row written in one copy is not
// visible in any other.
func TestTP006_ParallelRequestsGetIsolatedCopies(t *testing.T) {
	t.Parallel()
	forEachBackend(t, true, func(t *testing.T, e *env) {
		ctx := context.Background()
		s := e.service(func(o *Options) { o.PoolSize = 3 })
		if _, err := s.Build(ctx, "fresh"); err != nil {
			t.Fatalf("Build(fresh): %v", err)
		}

		const n = 8
		descs := make([]*Descriptor, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				descs[i], errs[i] = s.Request(ctx, "fresh", RequestOptions{})
			}()
		}
		wg.Wait()
		for i := range n {
			if errs[i] != nil {
				t.Fatalf("parallel Request %d: %v", i, errs[i])
			}
			d := descs[i]
			t.Cleanup(func() { _ = s.Release(context.Background(), d.ID, true) })
		}

		ids := map[string]int{}
		dsns := map[string]int{}
		for i, d := range descs {
			if prev, dup := ids[d.ID]; dup {
				t.Errorf("requests %d and %d got the same copy %s", prev, i, d.ID)
			}
			ids[d.ID] = i
			if prev, dup := dsns[d.DSN]; dup {
				t.Errorf("requests %d and %d got the same DSN %s", prev, i, d.DSN)
			}
			dsns[d.DSN] = i
			if !strings.HasPrefix(databaseName(d.DSN), CopyPrefix) {
				t.Errorf("request %d DSN %s does not name a %s copy", i, d.DSN, CopyPrefix)
			}
			if d.State != "fresh" || d.Template == "" || databaseName(d.DSN) == d.Template {
				t.Errorf("request %d descriptor = %+v; want a copy of the fresh template", i, d)
			}
			if rows := e.rows(t, d.DSN); len(rows) != 0 {
				t.Errorf("request %d got a copy with rows %v, want a clean copy", i, rows)
			}
		}

		e.writeRow(t, descs[0].DSN, "only-in-first")
		if got := e.rows(t, descs[0].DSN); !slices.Equal(got, []string{"only-in-first"}) {
			t.Fatalf("rows of the written copy = %v, want [only-in-first]", got)
		}
		for i := 1; i < n; i++ {
			if got := e.rows(t, descs[i].DSN); len(got) != 0 {
				t.Errorf("copy %d sees rows %v written in copy 0", i, got)
			}
		}

		leased := 0
		for _, c := range e.copies(t) {
			if c.Status == CopyLeased {
				leased++
			}
		}
		if leased != n {
			t.Errorf("registry holds %d leased copies, want %d", leased, n)
		}
	})
}

// TestTP006_DirtyReleaseIsNeverHandedOutAgain covers AC-002: a copy released
// as dirty is dropped and the next request gets a clean copy.
func TestTP006_DirtyReleaseIsNeverHandedOutAgain(t *testing.T) {
	t.Parallel()
	forEachBackend(t, true, func(t *testing.T, e *env) {
		ctx := context.Background()
		s := e.service(func(o *Options) { o.PoolSize = 2 })

		dirty := e.request(t, s, "fresh", RequestOptions{})
		e.writeRow(t, dirty.DSN, "dirty")
		if err := s.Release(ctx, dirty.ID, true); err != nil {
			t.Fatalf("Release(dirty): %v", err)
		}
		dirtyDB := databaseName(dirty.DSN)
		if e.hasDatabase(t, dirtyDB) {
			t.Errorf("dirty copy %s is still on the server after release", dirtyDB)
		}
		for _, c := range e.copies(t) {
			if c.ID == dirty.ID {
				t.Errorf("dirty copy %s is still in the registry: %+v", dirty.ID, c)
			}
		}

		for i := range 3 {
			d := e.request(t, s, "fresh", RequestOptions{})
			if d.ID == dirty.ID || databaseName(d.DSN) == dirtyDB {
				t.Fatalf("request %d after a dirty release got the dirty copy %s again", i, d.ID)
			}
			if rows := e.rows(t, d.DSN); len(rows) != 0 {
				t.Fatalf("request %d after a dirty release got rows %v, want a clean copy", i, rows)
			}
			if err := s.Release(ctx, d.ID, false); err != nil {
				t.Fatalf("Release(clean) %d: %v", i, err)
			}
		}
	})
}

// TestTP006_PerTestIsolationGivesNewCopyEachTime covers AC-002 per-test
// isolation: every per-test request gets a copy no one had before, and its
// release drops it.
func TestTP006_PerTestIsolationGivesNewCopyEachTime(t *testing.T) {
	t.Parallel()
	forEachBackend(t, true, func(t *testing.T, e *env) {
		ctx := context.Background()
		s := e.service(func(o *Options) { o.PoolSize = 2 })

		seen := map[string]bool{}
		for i := range 3 {
			d := e.request(t, s, "fresh", RequestOptions{PerTest: true})
			name := databaseName(d.DSN)
			if seen[d.ID] || seen[name] {
				t.Fatalf("per-test request %d got copy %s again", i, d.ID)
			}
			seen[d.ID], seen[name] = true, true
			if rows := e.rows(t, d.DSN); len(rows) != 0 {
				t.Fatalf("per-test request %d got rows %v", i, rows)
			}
			e.writeRow(t, d.DSN, fmt.Sprintf("test-%d", i))
			if err := s.Release(ctx, d.ID, false); err != nil {
				t.Fatalf("Release(per-test %d): %v", i, err)
			}
			if e.hasDatabase(t, name) {
				t.Errorf("per-test copy %s is still on the server after a clean release", name)
			}
		}
	})
}

// TestTP006_BuildWorksWhileSessionOpenOnTemplate covers a client left
// connected to a template: copying from it and rebuilding still succeed.
func TestTP006_BuildWorksWhileSessionOpenOnTemplate(t *testing.T) {
	t.Parallel()
	forEachBackend(t, true, func(t *testing.T, e *env) {
		ctx := context.Background()
		s := e.service(nil) // PoolSize 0: every request copies the template now
		res, err := s.Build(ctx, "fresh")
		if err != nil {
			t.Fatalf("Build(fresh): %v", err)
		}

		e.holdSession(t, res.Template)
		d := e.request(t, s, "fresh", RequestOptions{})
		if d.Template != res.Template {
			t.Errorf("copy made from %s, want %s", d.Template, res.Template)
		}
		if e.fake != nil && e.fake.sessionCount(res.Template) != 0 {
			t.Errorf("template %s still has %d sessions after a copy was made", res.Template, e.fake.sessionCount(res.Template))
		}

		e.holdSession(t, res.Template)
		appendFile(t, e.repoDir, "seeds/fresh.sql", "-- changed while a session is open\n")
		next, err := s.Build(ctx, "fresh")
		if err != nil {
			t.Fatalf("Build(fresh) while a session is open on %s: %v", res.Template, err)
		}
		if !next.Built || next.Template == res.Template {
			t.Fatalf("Build(fresh) after an input change = %+v; want a new template", next)
		}

		e.holdSession(t, next.Template)
		d2 := e.request(t, s, "fresh", RequestOptions{})
		if d2.Template != next.Template {
			t.Errorf("copy made from %s, want the new template %s", d2.Template, next.Template)
		}
	})
}

// TestTP007_DescriptorAndApp covers AC-002's app address: the descriptor
// carries TEST_DATABASE_URL and TEST_BASE_URL, the app answers the auth smoke
// request against its own copy, release stops the app, and no report shows
// a token.
func TestTP007_DescriptorAndApp(t *testing.T) {
	t.Parallel()
	forEachBackend(t, true, func(t *testing.T, e *env) {
		ctx := context.Background()
		s := e.service(nil)

		d := e.request(t, s, "initialized", RequestOptions{})
		if d.DSN == "" || d.AppURL == "" {
			t.Fatalf("descriptor = %+v; want a DSN and an app URL", d)
		}
		envs := d.Env()
		for _, want := range []string{
			"TEST_DATABASE_URL=" + d.DSN,
			"TEST_BASE_URL=" + d.AppURL,
			"LF_TESTENV_ID=" + d.ID,
			"LF_TESTENV_STATE=initialized",
			"LF_TESTENV_HASH=" + d.Hash,
			"LF_TESTENV_TOKEN_OWNER=" + fixtureOwnerToken,
		} {
			if !slices.Contains(envs, want) {
				t.Errorf("Env() lacks %q; got %q", want, envs)
			}
		}
		if d.Tokens["owner"] != fixtureOwnerToken {
			t.Errorf("Tokens = %v; want owner token", d.Tokens)
		}

		code, _, err := httpGet(t, d.AppURL+"/me", "")
		if err != nil {
			t.Fatalf("GET /me without a token: %v", err)
		}
		if code != http.StatusUnauthorized {
			t.Errorf("GET /me without a token: status %d, want 401", code)
		}
		code, body, err := httpGet(t, d.AppURL+"/me", d.Tokens["owner"])
		if err != nil {
			t.Fatalf("GET /me with the owner token: %v", err)
		}
		if code != http.StatusOK {
			t.Fatalf("GET /me with the owner token: status %d, body %s", code, body)
		}
		var me struct {
			Database string `json:"database"`
		}
		if err := json.Unmarshal(body, &me); err != nil {
			t.Fatalf("GET /me body %q: %v", body, err)
		}
		if me.Database != databaseName(d.DSN) || me.Database == d.Template {
			t.Errorf("app runs against database %q, want its own copy %q", me.Database, databaseName(d.DSN))
		}

		js, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		for name, out := range map[string]string{"json": string(js), "Report()": d.Report()} {
			if strings.Contains(out, fixtureOwnerToken) {
				t.Errorf("descriptor %s shows the owner token: %s", name, out)
			}
		}
		if !strings.Contains(d.Report(), d.ID) {
			t.Errorf("Report() = %q; want it to name the copy %s", d.Report(), d.ID)
		}

		if err := s.Release(ctx, d.ID, false); err != nil {
			t.Fatalf("Release: %v", err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			_, _, err := httpGet(t, d.AppURL+"/healthz", "")
			if err != nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("app at %s still answers 10s after release", d.AppURL)
			}
			time.Sleep(50 * time.Millisecond)
		}

		plain := e.request(t, s, "fresh", RequestOptions{})
		if plain.AppURL != "" {
			t.Errorf("fresh has no app but AppURL = %q", plain.AppURL)
		}
		for _, kv := range plain.Env() {
			if strings.HasPrefix(kv, "TEST_BASE_URL=") {
				t.Errorf("fresh has no app but Env() has %q", kv)
			}
		}
	})
}

// TestTP008_BrokenHealthCheckRebuildsOnceThenReportsRepair covers AC-003.
func TestTP008_BrokenHealthCheckRebuildsOnceThenReportsRepair(t *testing.T) {
	t.Parallel()
	forEachBackend(t, true, func(t *testing.T, e *env) {
		ctx := context.Background()
		editFile(t, e.repoDir, ".litefactory/test-states.yaml",
			"        run: 'LF_TESTENV_HELPER=health \"$LF_TESTENV_FIXTURE_BIN\" admin-present'\n",
			"        run: 'LF_TESTENV_HELPER=health \"$LF_TESTENV_FIXTURE_BIN\" admin-present'\n"+
				"      - name: workers-start\n"+
				"        run: 'echo \"workers did not start, token $LF_TESTENV_TOKEN_OWNER\" >&2; exit 3'\n")
		s := e.service(func(o *Options) { o.PoolSize = 1 })

		d, err := s.Request(ctx, "initialized", RequestOptions{})
		if err == nil {
			_ = s.Release(ctx, d.ID, true)
			t.Fatalf("Request with a failing health check handed out %+v", d)
		}
		if d != nil {
			t.Errorf("Request with a failing health check returned descriptor %+v alongside %v", d, err)
		}
		var rerr *RepairError
		if !errors.As(err, &rerr) {
			t.Fatalf("Request error = %v (%T); want a *RepairError", err, err)
		}
		if rerr.State != "initialized" || rerr.Check != "workers-start" {
			t.Errorf("RepairError = {State:%q Check:%q}; want initialized / workers-start", rerr.State, rerr.Check)
		}
		if !strings.HasPrefix(rerr.Template, TemplatePrefix+"initialized_") {
			t.Errorf("RepairError.Template = %q; want an initialized template", rerr.Template)
		}
		report := rerr.Report()
		for _, want := range []string{"initialized", "workers-start"} {
			if !strings.Contains(report, want) {
				t.Errorf("repair report %q does not name %q", report, want)
			}
		}
		if strings.Contains(report, fixtureOwnerToken) {
			t.Errorf("repair report shows the owner token: %s", report)
		}

		if n := seedRuns(t, e.repoDir, "initialized"); n != 2 {
			t.Errorf("seed ran %d times, want 2 (the build and exactly one rebuild)", n)
		}
		if n := e.server.builds(rerr.Template); n != 2 {
			t.Errorf("template %s created %d times, want 2 (the build and exactly one rebuild)", rerr.Template, n)
		}
		var status string
		for _, tpl := range e.templates(t) {
			if tpl.Name == rerr.Template {
				status = tpl.Status
			}
		}
		if status != TemplateRepair {
			t.Errorf("registry status of %s = %q, want %q", rerr.Template, status, TemplateRepair)
		}

		if d2, err := s.Request(ctx, "initialized", RequestOptions{}); err == nil {
			_ = s.Release(ctx, d2.ID, true)
			t.Errorf("second Request for a state in repair handed out %+v", d2)
		}
		for _, c := range e.copies(t) {
			if c.Status == CopyLeased {
				t.Errorf("a copy is leased while the state is in repair: %+v", c)
			}
		}
	})
}

// TestTP009_GCRemovesOldTemplatesAndLeakedCopies covers AC-004. It does not
// run in parallel: gc drops every unrecorded prefixed database on the
// server, which on the postgres backend includes other tests' databases.
func TestTP009_GCRemovesOldTemplatesAndLeakedCopies(t *testing.T) {
	forEachBackend(t, false, func(t *testing.T, e *env) {
		ctx := context.Background()
		now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
		clock := func() time.Time { return now }
		const ttl = time.Hour
		setup := e.service(func(o *Options) {
			o.PoolSize = 2
			o.LeaseTTL = ttl
			o.Now = clock
		})

		cur, err := setup.Build(ctx, "fresh")
		if err != nil {
			t.Fatalf("Build(fresh): %v", err)
		}
		pooled1 := e.request(t, setup, "fresh", RequestOptions{})
		pooled2 := e.request(t, setup, "fresh", RequestOptions{})
		active := e.request(t, setup, "fresh", RequestOptions{})
		for _, d := range []*Descriptor{pooled1, pooled2} {
			if err := setup.Release(ctx, d.ID, false); err != nil {
				t.Fatalf("Release(%s): %v", d.ID, err)
			}
		}

		suffix := randomHex(t, 4)
		oldTpl := TemplatePrefix + "fresh_0000000000000000"
		orphanTpl := TemplatePrefix + "orphan_" + suffix
		leaked := CopyPrefix + "leak_" + suffix
		stale := CopyPrefix + "stale_" + suffix
		_ = e.server.DropDatabase(ctx, oldTpl)

		mustCreate := func(name, template string) {
			t.Helper()
			if err := e.server.CreateDatabase(ctx, name, template); err != nil {
				t.Fatalf("create %s: %v", name, err)
			}
		}
		mustCreate(oldTpl, "")
		if e.fake != nil {
			if err := os.WriteFile(filepath.Join(e.server.DSN(oldTpl), "padding"), []byte(seedPadding), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := e.server.MarkTemplate(ctx, oldTpl); err != nil {
			t.Fatal(err)
		}
		if err := e.reg.PutTestEnvTemplate(ctx, store.TestEnvTemplate{
			Name: oldTpl, Repo: e.repo, State: "fresh", Hash: strings.Repeat("0", 64),
			Status: TemplateReady, CreatedAt: now.Add(-48 * time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
		mustCreate(orphanTpl, "")
		mustCreate(leaked, cur.Template)
		mustCreate(stale, cur.Template)
		if err := e.reg.PutTestEnvCopy(ctx, store.TestEnvCopy{
			ID: stale, Repo: e.repo, State: "fresh", Template: cur.Template, Status: CopyLeased,
			CreatedAt: now.Add(-3 * time.Hour), LeasedAt: now.Add(-2 * time.Hour),
		}); err != nil {
			t.Fatal(err)
		}

		activeDB := databaseName(active.DSN)
		copySize := e.size(t, cur.Template)
		bound := e.size(t, cur.Template) + e.size(t, activeDB) + copySize/2

		gc := e.service(func(o *Options) {
			o.PoolSize = 2
			o.LeaseTTL = ttl
			o.Now = clock
			o.DiskBoundBytes = bound
		})
		rep, err := gc.GC(ctx)
		if err != nil {
			t.Fatalf("GC: %v", err)
		}
		t.Logf("gc report: %+v", rep)

		for _, name := range []string{oldTpl, orphanTpl} {
			if !slices.Contains(rep.DroppedTemplates, name) {
				t.Errorf("DroppedTemplates = %v; want %s", rep.DroppedTemplates, name)
			}
		}
		for _, name := range []string{leaked, stale} {
			if !slices.Contains(rep.DroppedCopies, name) {
				t.Errorf("DroppedCopies = %v; want %s", rep.DroppedCopies, name)
			}
		}
		for _, name := range []string{oldTpl, orphanTpl, leaked, stale, databaseName(pooled1.DSN), databaseName(pooled2.DSN)} {
			if e.hasDatabase(t, name) {
				t.Errorf("%s is still on the server after gc", name)
			}
		}
		for _, name := range []string{cur.Template, activeDB} {
			if !e.hasDatabase(t, name) {
				t.Errorf("gc dropped %s, which is current or leased within its TTL", name)
			}
			if slices.Contains(rep.DroppedTemplates, name) || slices.Contains(rep.DroppedCopies, name) {
				t.Errorf("gc report lists %s as dropped", name)
			}
		}
		for _, tpl := range e.templates(t) {
			if tpl.Name == oldTpl {
				t.Errorf("registry still records the old template %+v", tpl)
			}
		}
		for _, c := range e.copies(t) {
			if c.ID == stale {
				t.Errorf("registry still records the leaked lease %+v", c)
			}
		}

		if rep.BoundBytes != bound {
			t.Errorf("BoundBytes = %d, want %d", rep.BoundBytes, bound)
		}
		if rep.OverBound || rep.BytesAfter > bound {
			t.Errorf("after gc: BytesAfter = %d, OverBound = %v; want at most %d and not over bound", rep.BytesAfter, rep.OverBound, bound)
		}
		if rep.BytesBefore <= rep.BytesAfter {
			t.Errorf("BytesBefore = %d, BytesAfter = %d; want gc to free space", rep.BytesBefore, rep.BytesAfter)
		}
		var onServer int64
		for _, name := range e.databases(t, "lf") {
			onServer += e.size(t, name)
		}
		if onServer > bound {
			t.Errorf("databases on the server use %d bytes after gc, bound %d", onServer, bound)
		}

		d := e.request(t, gc, "fresh", RequestOptions{})
		if d.Template != cur.Template {
			t.Errorf("request after gc copied %s, want the current template %s", d.Template, cur.Template)
		}
	})
}
