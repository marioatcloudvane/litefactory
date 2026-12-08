package store

import (
	"reflect"
	"testing"
	"time"
)

func TestTestEnvRegistryRoundTrip(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 9, 10, 0, 0, 123e6, time.UTC)

	tb := TestEnvTemplate{Name: "lft_b", Repo: "github:o/a", State: "seeded", Hash: "h1", Status: "ready", CreatedAt: now}
	ta := TestEnvTemplate{Name: "lft_a", Repo: "github:o/a", State: "empty", Hash: "h0", Status: "ready", CreatedAt: now}
	tc := TestEnvTemplate{Name: "lft_c", Repo: "github:o/b", State: "empty", Hash: "h2", Status: "ready", CreatedAt: now}
	for _, tpl := range []TestEnvTemplate{tb, ta, tc} {
		if err := db.PutTestEnvTemplate(ctx, tpl); err != nil {
			t.Fatal(err)
		}
	}
	tb.Status = "repair"
	if err := db.PutTestEnvTemplate(ctx, tb); err != nil {
		t.Fatal(err)
	}
	got, err := db.TestEnvTemplates(ctx, "github:o/a")
	if err != nil {
		t.Fatal(err)
	}
	if want := []TestEnvTemplate{ta, tb}; !reflect.DeepEqual(got, want) {
		t.Fatalf("templates of repo = %+v, want %+v", got, want)
	}
	if all, err := db.TestEnvTemplates(ctx, ""); err != nil || len(all) != 3 {
		t.Fatalf("all templates = %+v, %v", all, err)
	}
	if err := db.DeleteTestEnvTemplate(ctx, "lft_a"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteTestEnvTemplate(ctx, "lft_missing"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.TestEnvTemplates(ctx, "github:o/a"); len(got) != 1 || got[0].Name != "lft_b" {
		t.Fatalf("after delete = %+v", got)
	}

	pooled := TestEnvCopy{ID: "lfc_1", Repo: "github:o/a", State: "seeded", Template: "lft_b", Status: "pooled", CreatedAt: now}
	other := TestEnvCopy{ID: "lfc_2", Repo: "github:o/b", State: "empty", Template: "lft_c", Status: "pooled", CreatedAt: now}
	for _, c := range []TestEnvCopy{pooled, other} {
		if err := db.PutTestEnvCopy(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	leased := pooled
	leased.Status, leased.PerTest, leased.LeasedAt = "leased", true, now.Add(time.Minute)
	if err := db.PutTestEnvCopy(ctx, leased); err != nil {
		t.Fatal(err)
	}
	copies, err := db.TestEnvCopies(ctx, "github:o/a")
	if err != nil {
		t.Fatal(err)
	}
	if want := []TestEnvCopy{leased}; !reflect.DeepEqual(copies, want) {
		t.Fatalf("copies of repo = %+v, want %+v", copies, want)
	}
	all, err := db.TestEnvCopies(ctx, "")
	if err != nil || len(all) != 2 || !all[1].LeasedAt.IsZero() {
		t.Fatalf("all copies = %+v, %v", all, err)
	}
	if err := db.DeleteTestEnvCopy(ctx, "lfc_1"); err != nil {
		t.Fatal(err)
	}
	if copies, _ := db.TestEnvCopies(ctx, "github:o/a"); len(copies) != 0 {
		t.Fatalf("after delete = %+v", copies)
	}
	if err := db.PutTestEnvTemplate(ctx, TestEnvTemplate{}); err == nil {
		t.Fatal("template without a name accepted")
	}
	if err := db.PutTestEnvCopy(ctx, TestEnvCopy{}); err == nil {
		t.Fatal("copy without an id accepted")
	}
}
