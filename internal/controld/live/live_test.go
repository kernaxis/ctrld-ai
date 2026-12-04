//go:build live

// Package live exercises the real Control D APIs with GET requests only.
// Run with: CONTROLD_API_TOKEN_READ=... go test -tags live ./internal/controld/live/
// Tests assert shapes and never print account data.
package live

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/analytics"
	"github.com/kernaxis/ctrld-ai/internal/controld/dohverdict"
	"github.com/kernaxis/ctrld-ai/internal/controld/management"
)

func reader(t *testing.T) *management.Reader {
	t.Helper()
	token := os.Getenv("CONTROLD_API_TOKEN_READ")
	if token == "" {
		t.Skip("CONTROLD_API_TOKEN_READ is not set")
	}
	r, err := management.NewReader(config.NewSecret(token), management.Options{UserAgent: "ctrld-ai/live-test"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return c
}

func TestManagementReads(t *testing.T) {
	r := reader(t)
	c := ctx(t)
	if u, err := r.User(c); err != nil || u.PK == "" {
		t.Fatalf("User: err=%v, empty PK=%v", err, u == nil || u.PK == "")
	}
	profiles, err := r.Profiles(c)
	if err != nil {
		t.Fatalf("Profiles: %v", err)
	}
	for _, p := range profiles[:min(len(profiles), 2)] {
		if _, err := r.Filters(c, p.PK); err != nil {
			t.Errorf("Filters: %v", err)
		}
		if _, err := r.Groups(c, p.PK); err != nil {
			t.Errorf("Groups: %v", err)
		}
		if _, err := r.AllRules(c, p.PK); err != nil {
			t.Errorf("AllRules: %v", err)
		}
		if _, err := r.DefaultRule(c, p.PK); err != nil {
			t.Errorf("DefaultRule: %v", err)
		}
		if _, err := r.ProfileServices(c, p.PK); err != nil {
			t.Errorf("ProfileServices: %v", err)
		}
		if _, err := r.Options(c); err != nil {
			t.Errorf("Options: %v", err)
		}
	}
	if _, err := r.Devices(c); err != nil {
		t.Errorf("Devices: %v", err)
	}
	if _, err := r.DeviceTypes(c); err != nil {
		t.Errorf("DeviceTypes: %v", err)
	}
	if _, err := r.ServiceCategories(c); err != nil {
		t.Errorf("ServiceCategories: %v", err)
	}
	if _, err := r.Proxies(c); err != nil {
		t.Errorf("Proxies: %v", err)
	}
	if _, err := r.AnalyticsLevels(c); err != nil {
		t.Errorf("AnalyticsLevels: %v", err)
	}
	t.Logf("%d profiles decoded", len(profiles))
}

func TestAnalyticsReads(t *testing.T) {
	r := reader(t)
	c := ctx(t)
	a, err := analytics.New(config.NewSecret(os.Getenv("CONTROLD_API_TOKEN_READ")), r, analytics.Options{UserAgent: "ctrld-ai/live-test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Discover(c); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if _, err := a.DataAvailability(c); err != nil {
		t.Errorf("DataAvailability: %v", err)
	}
	w := analytics.Window{Start: time.Now().Add(-time.Hour), End: time.Now()}
	if _, err := a.Count(c, w, analytics.Filters{}); err != nil {
		t.Errorf("Count: %v", err)
	}
	if _, err := a.ActivityLog(c, analytics.ActivityPageRequest{Window: w, PageSize: 5}); err != nil {
		t.Errorf("ActivityLog: %v", err)
	}
}

func TestDoHVerdict(t *testing.T) {
	r := reader(t)
	c := ctx(t)
	devices, err := r.Devices(c)
	if err != nil || len(devices) == 0 {
		t.Skipf("no device to query (err=%v)", err)
	}
	d, err := dohverdict.New(dohverdict.Options{UserAgent: "ctrld-ai/live-test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Lookup(c, devices[0].Resolvers.UID, "example.com", "A"); err != nil {
		t.Errorf("Lookup: %v", err)
	}
}
