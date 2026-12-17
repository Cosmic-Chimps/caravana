package store

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/app/apptest"
)

// storeWithApp is a test store holding the whoami app.
func storeWithApp(t *testing.T) *Store {
	t.Helper()
	s := openTestStore(t)
	if _, err := s.SaveApp(context.Background(), apptest.Whoami().App, nil); err != nil {
		t.Fatalf("SaveApp: %v", err)
	}
	return s
}

func newDeployment(id string) app.Deployment {
	d := apptest.Whoami().Deployment
	d.ID = id
	return d
}

func TestDeployments(t *testing.T) {
	ctx := context.Background()

	t.Run("create", func(t *testing.T) {
		s := storeWithApp(t)
		if _, err := s.CreateDeployment(ctx, "nope", newDeployment("d1"), nil, nil, ""); !errors.Is(err, ErrNotFound) {
			t.Errorf("create for an unknown app = %v, want ErrNotFound", err)
		}

		rec, err := s.CreateDeployment(ctx, "whoami", newDeployment("d1"), nil, nil, "")
		if err != nil {
			t.Fatalf("CreateDeployment: %v", err)
		}
		if rec.Status != StatusPending || rec.JobVersion != nil || len(rec.Warnings) != 0 || rec.Error != "" {
			t.Errorf("new record = %+v, want pending with no job version, warnings or error", rec)
		}
		if rec.AppID != "whoami" || !reflect.DeepEqual(rec.Deployment, newDeployment("d1")) {
			t.Errorf("new record = %+v, want app whoami and the given deployment", rec)
		}
		got, err := s.GetDeployment(ctx, "d1")
		if err != nil || !reflect.DeepEqual(got, rec) {
			t.Errorf("GetDeployment = %+v, %v; want %+v", got, err, rec)
		}

		if _, err := s.CreateDeployment(ctx, "whoami", newDeployment("d1"), nil, nil, ""); !errors.Is(err, ErrAlreadyExists) {
			t.Errorf("duplicate create = %v, want ErrAlreadyExists", err)
		}
	})

	t.Run("list newest first", func(t *testing.T) {
		s := storeWithApp(t)
		for _, id := range []string{"d1", "d2", "d3"} {
			if _, err := s.CreateDeployment(ctx, "whoami", newDeployment(id), nil, nil, ""); err != nil {
				t.Fatalf("create %s: %v", id, err)
			}
		}
		assertListOrder(t, s, "d3", "d2", "d1")
	})

	t.Run("list order with identical timestamps", func(t *testing.T) {
		s := storeWithApp(t)
		fixed := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
		s.nowFn = func() time.Time { return fixed }
		for _, id := range []string{"a", "c", "b"} {
			if _, err := s.CreateDeployment(ctx, "whoami", newDeployment(id), nil, nil, ""); err != nil {
				t.Fatalf("create %s: %v", id, err)
			}
		}
		assertListOrder(t, s, "b", "c", "a") // insertion order decides
	})

	t.Run("not found", func(t *testing.T) {
		s := storeWithApp(t)
		if _, err := s.GetDeployment(ctx, "nope"); !errors.Is(err, ErrNotFound) {
			t.Errorf("GetDeployment(nope) = %v, want ErrNotFound", err)
		}
		if _, err := s.UpdateDeployment(ctx, "nope", DeploymentUpdate{Status: StatusRunning}); !errors.Is(err, ErrNotFound) {
			t.Errorf("UpdateDeployment(nope) = %v, want ErrNotFound", err)
		}
		if _, err := s.ListDeployments(ctx, "nope", 0); !errors.Is(err, ErrNotFound) {
			t.Errorf("ListDeployments(nope) = %v, want ErrNotFound", err)
		}
		list, err := s.ListDeployments(ctx, "whoami", 0)
		if err != nil || len(list) != 0 {
			t.Errorf("ListDeployments(whoami) = %v, %v; want empty", list, err)
		}
	})

	t.Run("update", func(t *testing.T) {
		s := storeWithApp(t)
		created, err := s.CreateDeployment(ctx, "whoami", newDeployment("d1"), nil, nil, "")
		if err != nil {
			t.Fatalf("create: %v", err)
		}

		warnings := []app.Warning{{Field: "services[0].ports", Message: "example"}}
		running, err := s.UpdateDeployment(ctx, "d1", DeploymentUpdate{Status: StatusRunning, Warnings: warnings})
		if err != nil {
			t.Fatalf("pending -> running: %v", err)
		}
		if !running.UpdatedAt.After(created.UpdatedAt) {
			t.Errorf("UpdatedAt did not move: %v -> %v", created.UpdatedAt, running.UpdatedAt)
		}

		withVersion, err := s.UpdateDeployment(ctx, "d1", DeploymentUpdate{Status: StatusRunning, JobVersion: new(uint64(3))})
		if err != nil {
			t.Fatalf("running -> running: %v", err)
		}
		if withVersion.JobVersion == nil || *withVersion.JobVersion != 3 {
			t.Errorf("JobVersion = %v, want 3", withVersion.JobVersion)
		}
		if !reflect.DeepEqual(withVersion.Warnings, warnings) {
			t.Errorf("warnings = %v, want %v kept", withVersion.Warnings, warnings)
		}

		digests := map[string]string{"web": "traefik/whoami@sha256:" + strings.Repeat("b", 64)}
		withDigests, err := s.UpdateDeployment(ctx, "d1", DeploymentUpdate{Status: StatusRunning, Digests: digests})
		if err != nil {
			t.Fatalf("running -> running with digests: %v", err)
		}
		if !reflect.DeepEqual(withDigests.Deployment.Digests, digests) || *withDigests.JobVersion != 3 {
			t.Errorf("digests = %v, version %v; want the new digests and version 3 kept", withDigests.Deployment.Digests, withDigests.JobVersion)
		}

		reverted, err := s.UpdateDeployment(ctx, "d1", DeploymentUpdate{Status: StatusReverted, Error: "health check failed"})
		if err != nil {
			t.Fatalf("running -> reverted: %v", err)
		}
		got, err := s.GetDeployment(ctx, "d1")
		if err != nil {
			t.Fatalf("GetDeployment: %v", err)
		}
		if !reflect.DeepEqual(got, reverted) || got.Status != StatusReverted || got.Error != "health check failed" || *got.JobVersion != 3 {
			t.Errorf("stored = %+v, want reverted with the error and job version 3", got)
		}
		if !reflect.DeepEqual(got.Deployment.Digests, digests) {
			t.Errorf("digests = %v, want %v kept", got.Deployment.Digests, digests)
		}
	})

	t.Run("list with a limit", func(t *testing.T) {
		s := storeWithApp(t)
		for _, id := range []string{"d1", "d2", "d3"} {
			if _, err := s.CreateDeployment(ctx, "whoami", newDeployment(id), nil, nil, ""); err != nil {
				t.Fatalf("create %s: %v", id, err)
			}
		}
		for _, tc := range []struct {
			limit int
			want  []string
		}{
			{1, []string{"d3"}},
			{2, []string{"d3", "d2"}},
			{5, []string{"d3", "d2", "d1"}},
			{0, []string{"d3", "d2", "d1"}},
			{-1, []string{"d3", "d2", "d1"}},
		} {
			list, err := s.ListDeployments(ctx, "whoami", tc.limit)
			if err != nil {
				t.Fatalf("ListDeployments(limit %d): %v", tc.limit, err)
			}
			if got := deploymentIDs(list); !slices.Equal(got, tc.want) {
				t.Errorf("limit %d: %v, want %v", tc.limit, got, tc.want)
			}
		}
	})

	t.Run("unfinished", func(t *testing.T) {
		s := storeWithApp(t)
		final := map[string]Status{"healthy": StatusHealthy, "failed": StatusFailed, "reverted": StatusReverted, "superseded": StatusSuperseded}
		for _, id := range []string{"pending", "running", "healthy", "failed", "reverted", "superseded"} {
			if _, err := s.CreateDeployment(ctx, "whoami", newDeployment(id), nil, nil, ""); err != nil {
				t.Fatalf("create %s: %v", id, err)
			}
			if id == "pending" {
				continue
			}
			if _, err := s.UpdateDeployment(ctx, id, DeploymentUpdate{Status: StatusRunning}); err != nil {
				t.Fatalf("%s -> running: %v", id, err)
			}
			if st, ok := final[id]; ok {
				if _, err := s.UpdateDeployment(ctx, id, DeploymentUpdate{Status: st}); err != nil {
					t.Fatalf("%s -> %s: %v", id, st, err)
				}
			}
		}
		list, err := s.ListUnfinishedDeployments(ctx)
		if err != nil {
			t.Fatalf("ListUnfinishedDeployments: %v", err)
		}
		if got := deploymentIDs(list); !slices.Equal(got, []string{"pending", "running"}) {
			t.Errorf("unfinished = %v, want [pending running] (oldest first)", got)
		}
	})
}

func deploymentIDs(list []DeploymentRecord) []string {
	var ids []string
	for _, d := range list {
		ids = append(ids, d.Deployment.ID)
	}
	return ids
}

func assertListOrder(t *testing.T, s *Store, want ...string) {
	t.Helper()
	list, err := s.ListDeployments(context.Background(), "whoami", 0)
	if err != nil {
		t.Fatalf("ListDeployments: %v", err)
	}
	if got := deploymentIDs(list); !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestTransitions(t *testing.T) {
	ctx := context.Background()
	all := []Status{StatusPending, StatusRunning, StatusHealthy, StatusFailed, StatusReverted, StatusSuperseded}
	allowed := map[[2]Status]bool{
		{StatusPending, StatusRunning}:    true,
		{StatusPending, StatusFailed}:     true,
		{StatusPending, StatusSuperseded}: true,
		{StatusRunning, StatusRunning}:    true,
		{StatusRunning, StatusHealthy}:    true,
		{StatusRunning, StatusFailed}:     true,
		{StatusRunning, StatusReverted}:   true,
		{StatusRunning, StatusSuperseded}: true,
	}
	// How to bring a new deployment to each status.
	pathTo := map[Status][]Status{
		StatusPending:    nil,
		StatusRunning:    {StatusRunning},
		StatusHealthy:    {StatusRunning, StatusHealthy},
		StatusFailed:     {StatusFailed},
		StatusReverted:   {StatusRunning, StatusReverted},
		StatusSuperseded: {StatusSuperseded},
	}

	for _, from := range all {
		for _, to := range append(all, "bogus") {
			t.Run(string(from)+"->"+string(to), func(t *testing.T) {
				s := storeWithApp(t)
				if _, err := s.CreateDeployment(ctx, "whoami", newDeployment("d1"), nil, nil, ""); err != nil {
					t.Fatalf("create: %v", err)
				}
				for _, step := range pathTo[from] {
					if _, err := s.UpdateDeployment(ctx, "d1", DeploymentUpdate{Status: step}); err != nil {
						t.Fatalf("reach %s via %s: %v", from, step, err)
					}
				}
				before, _ := s.GetDeployment(ctx, "d1")

				_, err := s.UpdateDeployment(ctx, "d1", DeploymentUpdate{Status: to, Error: "x"})
				if allowed[[2]Status{from, to}] {
					if err != nil {
						t.Errorf("%s -> %s = %v, want allowed", from, to, err)
					}
					return
				}
				if !errors.Is(err, ErrInvalidTransition) {
					t.Errorf("%s -> %s = %v, want ErrInvalidTransition", from, to, err)
				}
				if after, _ := s.GetDeployment(ctx, "d1"); !reflect.DeepEqual(after, before) {
					t.Errorf("rejected change modified the record: %+v -> %+v", before, after)
				}
			})
		}
	}
}

// A pending deployment whose register ran out of time keeps the error while Caravana looks for the
// job (task tsc2); finding it clears the error, and any other status keeps it as a write does.
func TestNoteDeploymentError(t *testing.T) {
	ctx := context.Background()
	const text = "nomad unavailable: register job whoami: Nomad at http://x didn't answer in time"
	newPending := func(t *testing.T) *Store {
		s := storeWithApp(t)
		if _, err := s.CreateDeployment(ctx, "whoami", newDeployment("d1"), nil, nil, ""); err != nil {
			t.Fatalf("create: %v", err)
		}
		return s
	}

	t.Run("a pending record keeps the error and stays pending", func(t *testing.T) {
		s := newPending(t)
		rec, err := s.NoteDeploymentError(ctx, "d1", text)
		if err != nil {
			t.Fatalf("NoteDeploymentError = %v", err)
		}
		if rec.Status != StatusPending || rec.Error != text || rec.JobVersion != nil {
			t.Errorf("record = %s %q v%v, want pending with the error and no version", rec.Status, rec.Error, rec.JobVersion)
		}
		got, _ := s.GetDeployment(ctx, "d1")
		if got.Error != text {
			t.Errorf("stored error = %q, want %q", got.Error, text)
		}
	})

	t.Run("running clears it and failed replaces it", func(t *testing.T) {
		s := newPending(t)
		if _, err := s.NoteDeploymentError(ctx, "d1", text); err != nil {
			t.Fatal(err)
		}
		v := uint64(3)
		rec, err := s.UpdateDeployment(ctx, "d1", DeploymentUpdate{Status: StatusRunning, JobVersion: &v})
		if err != nil || rec.Error != "" || rec.JobVersion == nil || rec.RegisteredAt == nil {
			t.Fatalf("running = %+v, %v; want no error, the version and RegisteredAt", rec, err)
		}

		s = newPending(t)
		if _, err := s.NoteDeploymentError(ctx, "d1", text); err != nil {
			t.Fatal(err)
		}
		rec, err = s.UpdateDeployment(ctx, "d1", DeploymentUpdate{Status: StatusFailed, Error: "other"})
		if err != nil || rec.Error != "other" {
			t.Errorf("failed = %q, %v; want its own error", rec.Error, err)
		}
	})

	t.Run("a running record can't take it, and an unknown one is not found", func(t *testing.T) {
		s := newPending(t)
		if _, err := s.UpdateDeployment(ctx, "d1", DeploymentUpdate{Status: StatusRunning}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.NoteDeploymentError(ctx, "d1", text); !errors.Is(err, ErrInvalidTransition) {
			t.Errorf("on a running record = %v, want ErrInvalidTransition", err)
		}
		if got, _ := s.GetDeployment(ctx, "d1"); got.Error != "" {
			t.Errorf("error = %q, want it untouched", got.Error)
		}
		if _, err := s.NoteDeploymentError(ctx, "nope", text); !errors.Is(err, ErrNotFound) {
			t.Errorf("on an unknown record = %v, want ErrNotFound", err)
		}
	})
}

func TestLatestHealthyDeployment(t *testing.T) {
	ctx := context.Background()
	s := storeWithApp(t)
	if _, err := s.LatestHealthyDeployment(ctx, "whoami"); !errors.Is(err, ErrNotFound) {
		t.Errorf("with no deployments = %v, want ErrNotFound", err)
	}

	// end creates a deployment and moves it to a final status.
	end := func(id string, final Status) {
		t.Helper()
		if _, err := s.CreateDeployment(ctx, "whoami", newDeployment(id), nil, nil, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateDeployment(ctx, id, DeploymentUpdate{Status: StatusRunning}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateDeployment(ctx, id, DeploymentUpdate{Status: final}); err != nil {
			t.Fatal(err)
		}
	}
	end("failed", StatusFailed)
	if _, err := s.LatestHealthyDeployment(ctx, "whoami"); !errors.Is(err, ErrNotFound) {
		t.Errorf("with only a failed deployment = %v, want ErrNotFound", err)
	}
	end("h1", StatusHealthy)
	end("reverted", StatusReverted)
	end("superseded", StatusSuperseded)
	if got, err := s.LatestHealthyDeployment(ctx, "whoami"); err != nil || got.Deployment.ID != "h1" {
		t.Errorf("= %s, %v; want h1", got.Deployment.ID, err)
	}
	end("h2", StatusHealthy)
	if got, err := s.LatestHealthyDeployment(ctx, "whoami"); err != nil || got.Deployment.ID != "h2" {
		t.Errorf("= %s, %v; want h2, the newest healthy one", got.Deployment.ID, err)
	}
}

// storeWithApps is a test store holding three apps (blog, shop, whoami) and
// no deployments.
func storeWithApps(t *testing.T) *Store {
	t.Helper()
	s := openTestStore(t)
	for _, id := range []string{"blog", "shop", "whoami"} {
		a := apptest.Whoami().App
		a.ID = id
		if _, err := s.SaveApp(context.Background(), a, nil); err != nil {
			t.Fatalf("SaveApp %s: %v", id, err)
		}
	}
	return s
}

func TestLatestDeployments(t *testing.T) {
	ctx := context.Background()

	t.Run("empty", func(t *testing.T) {
		s := storeWithApps(t)
		got, err := s.LatestDeployments(ctx)
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("LatestDeployments with no deployments = %#v, %v; want an empty, non-nil map", got, err)
		}
	})

	t.Run("newest of each app", func(t *testing.T) {
		s := storeWithApps(t)
		// Interleaved: the clock moves a second per write.
		for _, d := range []struct{ app, id string }{
			{"blog", "b1"}, {"whoami", "w1"}, {"blog", "b2"}, {"whoami", "w2"}, {"blog", "b3"},
		} {
			if _, err := s.CreateDeployment(ctx, d.app, newDeployment(d.id), nil, nil, ""); err != nil {
				t.Fatalf("create %s: %v", d.id, err)
			}
		}
		got, err := s.LatestDeployments(ctx)
		if err != nil {
			t.Fatalf("LatestDeployments: %v", err)
		}
		if len(got) != 2 || got["blog"].Deployment.ID != "b3" || got["whoami"].Deployment.ID != "w2" {
			t.Errorf("LatestDeployments = %v, want blog b3 and whoami w2 (shop has none)", got)
		}
		if _, ok := got["shop"]; ok {
			t.Error("an app without deployments is in the map")
		}
		want, err := s.GetDeployment(ctx, "b3")
		if err != nil || !reflect.DeepEqual(got["blog"], want) {
			t.Errorf("record = %+v, want the stored b3 %+v (%v)", got["blog"], want, err)
		}
	})

	t.Run("ties are broken by ID", func(t *testing.T) {
		s := storeWithApps(t)
		fixed := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
		s.nowFn = func() time.Time { return fixed }
		for _, id := range []string{"c", "a", "b"} {
			if _, err := s.CreateDeployment(ctx, "blog", newDeployment(id), nil, nil, ""); err != nil {
				t.Fatalf("create %s: %v", id, err)
			}
		}
		got, err := s.LatestDeployments(ctx)
		if err != nil {
			t.Fatalf("LatestDeployments: %v", err)
		}
		if got["blog"].Deployment.ID != "a" {
			t.Errorf("latest of a tie = %q, want %q (lowest ID, whatever the insertion order)", got["blog"].Deployment.ID, "a")
		}
	})
}

func TestListRecentDeployments(t *testing.T) {
	ctx := context.Background()
	s := storeWithApps(t)

	empty, err := s.ListRecentDeployments(ctx, 10)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("ListRecentDeployments with none = %#v, %v; want an empty, non-nil slice", empty, err)
	}

	for _, d := range []struct{ app, id string }{
		{"blog", "d1"}, {"whoami", "d2"}, {"blog", "d3"}, {"shop", "d4"}, {"whoami", "d5"},
	} {
		if _, err := s.CreateDeployment(ctx, d.app, newDeployment(d.id), nil, nil, ""); err != nil {
			t.Fatalf("create %s: %v", d.id, err)
		}
	}
	for _, tc := range []struct {
		limit int
		want  []string
	}{
		{1, []string{"d5"}},
		{3, []string{"d5", "d4", "d3"}},
		{5, []string{"d5", "d4", "d3", "d2", "d1"}},
		{50, []string{"d5", "d4", "d3", "d2", "d1"}},
	} {
		list, err := s.ListRecentDeployments(ctx, tc.limit)
		if err != nil {
			t.Fatalf("ListRecentDeployments(%d): %v", tc.limit, err)
		}
		if got := deploymentIDs(list); !slices.Equal(got, tc.want) {
			t.Errorf("limit %d: %v, want %v (newest first, across apps)", tc.limit, got, tc.want)
		}
	}
	list, _ := s.ListRecentDeployments(ctx, 2)
	if list[0].AppID != "whoami" || list[1].AppID != "shop" {
		t.Errorf("app IDs = %q, %q; want whoami, shop", list[0].AppID, list[1].AppID)
	}

	// A limit below 1 is the caller's mistake, not "no limit": the API
	// validates it, and the store returns nothing rather than everything.
	if got, err := s.ListRecentDeployments(ctx, 0); err != nil || len(got) != 0 {
		t.Errorf("ListRecentDeployments(0) = %v, %v; want nothing", got, err)
	}
}

func TestListRecentDeploymentsIn(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	for _, id := range []string{"lab--staging--web", "lab--production--web", "other--staging--web", "legacy"} {
		a := apptest.Whoami().App
		a.ID = id
		if _, err := s.SaveApp(ctx, a, nil); err != nil {
			t.Fatalf("SaveApp %s: %v", id, err)
		}
	}
	if got, err := s.ListRecentDeploymentsIn(ctx, "lab", "staging", 10); err != nil || got == nil || len(got) != 0 {
		t.Errorf("with none = %#v, %v; want an empty, non-nil slice", got, err)
	}

	// Many deployments elsewhere must not push the place's old ones out of the list.
	for _, d := range []struct{ app, id string }{
		{"lab--staging--web", "s1"}, {"lab--production--web", "p1"}, {"lab--staging--web", "s2"},
		{"other--staging--web", "o1"}, {"legacy", "l1"}, {"lab--production--web", "p2"}, {"other--staging--web", "o2"},
	} {
		if _, err := s.CreateDeployment(ctx, d.app, newDeployment(d.id), nil, nil, ""); err != nil {
			t.Fatalf("create %s: %v", d.id, err)
		}
	}
	for _, tc := range []struct {
		name         string
		project, env string
		limit        int
		want         []string
	}{
		{"staging of lab, newest first", "lab", "staging", 10, []string{"s2", "s1"}},
		{"limited", "lab", "staging", 1, []string{"s2"}},
		{"production of lab", "lab", "production", 10, []string{"p2", "p1"}},
		{"another project's staging", "other", "staging", 10, []string{"o2", "o1"}},
		{"an app from before projects is Default's production", "default", "production", 10, []string{"l1"}},
		{"an environment without deployments", "lab", "preview", 10, []string{}},
		{"a limit below 1 is none", "lab", "staging", 0, []string{}},
	} {
		list, err := s.ListRecentDeploymentsIn(ctx, tc.project, tc.env, tc.limit)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		got := deploymentIDs(list)
		if len(got) == 0 && len(tc.want) == 0 {
			continue
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestListDeploymentsBefore(t *testing.T) {
	ctx := context.Background()
	s := storeWithApps(t)
	created := map[string]time.Time{}
	for _, d := range []struct{ app, id string }{
		{"whoami", "d1"}, {"blog", "b1"}, {"whoami", "d2"}, {"whoami", "d3"}, {"whoami", "d4"},
	} {
		rec, err := s.CreateDeployment(ctx, d.app, newDeployment(d.id), nil, nil, "")
		if err != nil {
			t.Fatalf("create %s: %v", d.id, err)
		}
		created[d.id] = rec.CreatedAt
	}

	for _, tc := range []struct {
		name   string
		before time.Time
		limit  int
		want   []string
	}{
		{"older than the newest", created["d4"], 10, []string{"d3", "d2", "d1"}},
		{"limited", created["d4"], 2, []string{"d3", "d2"}},
		{"the cursor itself is excluded", created["d2"], 10, []string{"d1"}},
		{"nothing is older than the oldest", created["d1"], 10, nil},
		{"another app's deployments never appear", created["d3"], 10, []string{"d2", "d1"}},
		{"after everything gives everything", created["d4"].Add(time.Hour), 10, []string{"d4", "d3", "d2", "d1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list, err := s.ListDeploymentsBefore(ctx, "whoami", tc.before, tc.limit)
			if err != nil {
				t.Fatalf("ListDeploymentsBefore: %v", err)
			}
			if list == nil {
				t.Error("got a nil slice, want an empty one so callers can range over it")
			}
			if got := deploymentIDs(list); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}

	if _, err := s.ListDeploymentsBefore(ctx, "ghost", created["d4"], 10); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown app = %v, want ErrNotFound", err)
	}
	if got, err := s.ListDeploymentsBefore(ctx, "whoami", created["d4"], 0); err != nil || len(got) != 0 {
		t.Errorf("limit 0 = %v, %v; want nothing (the caller's mistake, never everything)", got, err)
	}
}

func TestDeploymentDefinition(t *testing.T) {
	ctx := context.Background()
	s := storeWithApp(t)

	def := apptest.Whoami().App
	def.Services[0].Env = []app.EnvVar{{Name: "MODE", Value: "a"}}
	def.Services[0].Secrets = []app.Secret{{Name: "TOKEN", Value: new("s3cret")}}

	created, err := s.CreateDeployment(ctx, "whoami", newDeployment("d2"), &def, nil, "d1")
	if err != nil {
		t.Fatalf("CreateDeployment: %v", err)
	}
	old, err := s.CreateDeployment(ctx, "whoami", newDeployment("d0"), nil, nil, "")
	if err != nil {
		t.Fatalf("CreateDeployment: %v", err)
	}

	t.Run("round trip without secret values", func(t *testing.T) {
		got, err := s.GetDeployment(ctx, "d2")
		if err != nil {
			t.Fatal(err)
		}
		want := def.WithoutSecretValues()
		if !reflect.DeepEqual(got.Definition, &want) || !reflect.DeepEqual(created.Definition, &want) {
			t.Errorf("Definition = %+v, want %+v", got.Definition, want)
		}
		if got.Source != "d1" {
			t.Errorf("Source = %q, want d1", got.Source)
		}
		if got.Definition.Services[0].Secrets[0].Value != nil {
			t.Error("a secret value was stored")
		}
	})

	t.Run("none recorded", func(t *testing.T) {
		if old.Definition != nil || old.Source != "" {
			t.Errorf("Definition = %v, Source = %q, want nil and empty", old.Definition, old.Source)
		}
	})

	t.Run("updates keep them", func(t *testing.T) {
		upd, err := s.UpdateDeployment(ctx, "d2", DeploymentUpdate{Status: StatusRunning, JobVersion: new(uint64(3))})
		if err != nil {
			t.Fatal(err)
		}
		if upd.Definition == nil || upd.Source != "d1" {
			t.Errorf("after update: Definition = %v, Source = %q", upd.Definition, upd.Source)
		}
	})

	t.Run("listed", func(t *testing.T) {
		recs, err := s.ListDeployments(ctx, "whoami", 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range recs {
			if r.Deployment.ID == "d2" && (r.Definition == nil || r.Source != "d1") {
				t.Errorf("listed d2 lost its definition or source")
			}
		}
	})
}

func TestTerminalStatuses(t *testing.T) {
	got := terminalStatuses()
	want := []Status{StatusFailed, StatusHealthy, StatusReverted, StatusSuperseded}
	if !slices.Equal(got, want) {
		t.Errorf("terminalStatuses = %v, want %v", got, want)
	}
	for _, st := range got {
		if _, has := allowedNext[st]; has {
			t.Errorf("%s is listed as final but has a way out", st)
		}
	}
}

func TestListDeploymentsIn(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	for _, id := range []string{"lab--staging--web", "lab--production--web", "other--staging--web"} {
		a := apptest.Whoami().App
		a.ID = id
		if _, err := s.SaveApp(ctx, a, nil); err != nil {
			t.Fatalf("SaveApp %s: %v", id, err)
		}
	}

	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	from, to := base, base.Add(time.Hour)
	// add makes a deployment, brings it to status and sets its two times.
	add := func(appID, id string, status Status, created, updated time.Time) {
		t.Helper()
		if _, err := s.CreateDeployment(ctx, appID, newDeployment(id), nil, nil, ""); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
		switch status {
		case StatusPending:
		case StatusHealthy, StatusReverted:
			for _, step := range []Status{StatusRunning, status} {
				if _, err := s.UpdateDeployment(ctx, id, DeploymentUpdate{Status: step}); err != nil {
					t.Fatalf("%s -> %s: %v", id, step, err)
				}
			}
		default:
			if _, err := s.UpdateDeployment(ctx, id, DeploymentUpdate{Status: status}); err != nil {
				t.Fatalf("%s -> %s: %v", id, status, err)
			}
		}
		if _, err := s.db.ExecContext(ctx, "UPDATE deployments SET created_at = ?, updated_at = ? WHERE id = ?",
			formatTime(created), formatTime(updated), id); err != nil {
			t.Fatalf("set times of %s: %v", id, err)
		}
	}
	const web = "lab--staging--web"
	add(web, "late", StatusHealthy, base.Add(40*time.Minute), base.Add(45*time.Minute))
	add(web, "early", StatusHealthy, base.Add(10*time.Minute), base.Add(20*time.Minute))
	add(web, "ended-in", StatusFailed, base.Add(-2*time.Hour), base.Add(5*time.Minute))
	add(web, "ended-in-reverted", StatusReverted, base.Add(-2*time.Hour), base.Add(6*time.Minute))
	add(web, "ended-in-superseded", StatusSuperseded, base.Add(-2*time.Hour), base.Add(7*time.Minute))
	add(web, "running-before", StatusRunning, base.Add(-2*time.Hour), base.Add(30*time.Minute))
	add(web, "pending-before", StatusPending, base.Add(-2*time.Hour), base.Add(30*time.Minute))
	add(web, "ended-before", StatusHealthy, base.Add(-3*time.Hour), base.Add(-2*time.Hour))
	add(web, "after", StatusHealthy, to.Add(time.Minute), to.Add(2*time.Minute))
	add(web, "at-from", StatusRunning, from, from)
	add(web, "at-to", StatusRunning, to, to)
	add(web, "ended-at-from", StatusHealthy, base.Add(-time.Hour), from)
	add(web, "ended-at-to", StatusHealthy, base.Add(-time.Hour), to)
	add("lab--production--web", "other-env", StatusHealthy, base.Add(15*time.Minute), base.Add(16*time.Minute))
	add("other--staging--web", "other-project", StatusHealthy, base.Add(15*time.Minute), base.Add(16*time.Minute))

	list, err := s.ListDeploymentsIn(ctx, "lab", "staging", from, to)
	if err != nil {
		t.Fatalf("ListDeploymentsIn: %v", err)
	}
	// Oldest first by creation; equal creation times (the three -2h rows) fall
	// back to insertion order.
	want := []string{
		"ended-in", "ended-in-reverted", "ended-in-superseded", "ended-at-from", "ended-at-to",
		"at-from", "early", "late", "at-to",
	}
	if got := deploymentIDs(list); !slices.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
	for _, rec := range list {
		if rec.Deployment.ID == "early" && (rec.Status != StatusHealthy || rec.AppID != web) {
			t.Errorf("early = %+v, want the whole record", rec)
		}
	}

	none, err := s.ListDeploymentsIn(ctx, "lab", "staging", base.Add(24*time.Hour), base.Add(25*time.Hour))
	if err != nil || none != nil {
		t.Errorf("empty range = %v, %v; want nil, nil", none, err)
	}
	if got, _ := s.ListDeploymentsIn(ctx, "nope", "staging", from, to); got != nil {
		t.Errorf("unknown place = %v, want nil", got)
	}
	if got, _ := s.ListDeploymentsIn(ctx, "other", "staging", from, to); !slices.Equal(deploymentIDs(got), []string{"other-project"}) {
		t.Errorf("other project = %v", deploymentIDs(got))
	}
}
