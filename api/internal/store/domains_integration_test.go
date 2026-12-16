package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"airstrip/api/internal/domain"
)

func TestIntegrationAppDomains(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	u := signIn(t, s, "dana", false)
	app := domain.App{
		WorkspaceID: u.WorkspaceID, OwnerID: u.ID, RepoID: 1, RepoFullName: "acme/site", InstallationID: 7, DefaultBranch: "main",
		Builder: domain.BuilderStatic, Port: 8080, HealthPath: "/", CPU: 256, MemoryMB: 512, Replicas: 1,
		Status: domain.AppStatusNew, Kind: domain.AppKindWeb, Name: "site",
	}
	if err := s.CreateApp(ctx, &app); err != nil {
		t.Fatal(err)
	}
	other := app
	other.ID, other.Slug, other.Name, other.RepoID = "", "", "other", 2
	if err := s.CreateApp(ctx, &other); err != nil {
		t.Fatal(err)
	}

	d := domain.AppDomain{AppID: app.ID, Domain: "www.example.com"}
	if err := s.CreateAppDomain(ctx, &d); err != nil {
		t.Fatal(err)
	}
	if d.Status != domain.DomainPending || d.CreatedAt.IsZero() {
		t.Fatalf("defaults: %+v", d)
	}
	// Same hostname on another app is a conflict: a name routes to one place.
	if err := s.CreateAppDomain(ctx, &domain.AppDomain{AppID: other.ID, Domain: "www.example.com"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	// The check constraint refuses anything not lowercased.
	if err := s.CreateAppDomain(ctx, &domain.AppDomain{AppID: app.ID, Domain: "Upper.example.com"}); err == nil {
		t.Fatal("uppercase domain must be refused by the table")
	}
	if err := s.CreateAppDomain(ctx, &domain.AppDomain{AppID: app.ID, Domain: "api.example.com", Status: domain.DomainActive}); err != nil {
		t.Fatal(err)
	}

	list, err := s.ListAppDomains(ctx, app.ID)
	if err != nil || len(list) != 2 || list[0].Domain != "www.example.com" || list[1].Domain != "api.example.com" {
		t.Fatalf("list: %v %+v", err, list)
	}
	if got, _ := s.ListAppDomains(ctx, other.ID); len(got) != 0 {
		t.Fatalf("other app's list: %+v", got)
	}
	prog, err := s.ListAppDomainsInProgress(ctx)
	if err != nil || len(prog) != 1 || prog[0].Domain != "www.example.com" {
		t.Fatalf("in progress: %v %+v", err, prog)
	}
	active, err := s.ActiveAppDomains(ctx, app.ID)
	if err != nil || len(active) != 1 || active[0] != "api.example.com" {
		t.Fatalf("active: %v %v", err, active)
	}

	// Advance the pending one through issuing to active.
	d.Status, d.CertificateArn, d.ValidationName, d.ValidationValue = domain.DomainIssuing, "arn:cert", "_abc.www.example.com", "_xyz.acm-validations.aws"
	if err := s.UpdateAppDomain(ctx, d); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetAppDomain(ctx, app.ID, "www.example.com")
	if err != nil || got.Status != domain.DomainIssuing || got.CertificateArn != "arn:cert" || got.ValidationName != "_abc.www.example.com" || got.ActivatedAt != nil {
		t.Fatalf("after update: %v %+v", err, got)
	}
	now := time.Now().Truncate(time.Millisecond)
	d.Status, d.ActivatedAt = domain.DomainActive, &now
	if err := s.UpdateAppDomain(ctx, d); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetAppDomain(ctx, app.ID, "www.example.com")
	if got.ActivatedAt == nil || !got.ActivatedAt.Equal(now) {
		t.Fatalf("activated_at: %+v", got.ActivatedAt)
	}
	if prog, _ := s.ListAppDomainsInProgress(ctx); len(prog) != 0 {
		t.Fatalf("nothing should be in progress: %+v", prog)
	}
	if active, _ := s.ActiveAppDomains(ctx, app.ID); len(active) != 2 || active[0] != "api.example.com" || active[1] != "www.example.com" {
		t.Fatalf("active sorted: %v", active)
	}

	// Rows belong to their app: a lookup with the wrong app is not found.
	if _, err := s.GetAppDomain(ctx, other.ID, "www.example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong app: %v", err)
	}
	if err := s.UpdateAppDomain(ctx, domain.AppDomain{AppID: other.ID, Domain: "www.example.com", Status: domain.DomainFailed}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update wrong app: %v", err)
	}
	if err := s.DeleteAppDomain(ctx, other.ID, "www.example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete wrong app: %v", err)
	}
	if err := s.DeleteAppDomain(ctx, app.ID, "www.example.com"); err != nil {
		t.Fatal(err)
	}
	// Once removed the name is free again, and deleting the app takes the rest.
	if err := s.CreateAppDomain(ctx, &domain.AppDomain{AppID: other.ID, Domain: "www.example.com"}); err != nil {
		t.Fatalf("re-add after delete: %v", err)
	}
	if err := s.DeleteApp(ctx, app.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ListAppDomains(ctx, app.ID); len(list) != 0 {
		t.Fatalf("cascade: %+v", list)
	}
}
