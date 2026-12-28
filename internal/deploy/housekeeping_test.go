package deploy

import (
	"context"
	"testing"

	"github.com/alperb/daemontty/internal/runtime"
	"github.com/alperb/daemontty/internal/store"
)

func (f *fakeRT) addContainer(c runtime.Container) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.containers[c.ID] = &c
}

func (f *fakeRT) hasImage(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.present[id]
}

func TestSweepOrphans(t *testing.T) {
	e := setup(t)
	live := e.deploy(t, "img:1", nil)
	managed := func(app, deploy string) map[string]string {
		return map[string]string{runtime.LabelManaged: "true", runtime.LabelApp: app, runtime.LabelDeploy: deploy}
	}
	e.rt.addContainer(runtime.Container{ID: "crashed-mid-deploy", Labels: managed("web", "99")})
	e.rt.addContainer(runtime.Container{ID: "deleted-app", Labels: managed("gone", "7")})
	e.rt.addContainer(runtime.Container{ID: "not-ours", Labels: map[string]string{"com.example": "x"}})

	n, err := e.d.SweepOrphans(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("swept %d, %v", n, err)
	}
	for _, id := range []string{live.ContainerID, "not-ours"} {
		if _, ok := e.rt.containers[id]; !ok {
			t.Errorf("%s was removed", id)
		}
	}
	for _, id := range []string{"crashed-mid-deploy", "deleted-app"} {
		if _, ok := e.rt.containers[id]; ok {
			t.Errorf("orphan %s survived", id)
		}
	}
}

func TestPruneKeepsRecentInFlightAndForeignImages(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.d.CountImagesKept = 2

	d1 := e.deploy(t, "img:1", nil)
	d2 := e.deploy(t, "img:2", nil)
	e.rt.exitOnRun = true
	failed := e.deploy(t, "img:crashes", nil)
	e.rt.exitOnRun = false
	d3 := e.deploy(t, "img:3", nil)
	d4 := e.deploy(t, "img:4", nil)
	e.d.Wait()

	e.rt.registry["foreign"] = "sha256:foreign"
	e.rt.Pull(ctx, "foreign", nil, nil)

	inFlight, _ := e.st.CreateDeploy(ctx, store.Deploy{AppID: e.app.ID, Image: "img:5", Trigger: "api"})
	e.rt.Pull(ctx, "img:5", nil, nil)
	e.st.SetDeployImageID(ctx, inFlight.ID, "sha256:img:5")

	if _, err := e.d.PruneImages(ctx); err != nil {
		t.Fatal(err)
	}
	for _, d := range []store.Deploy{d3, d4} {
		if !e.rt.hasImage(d.ImageID) {
			t.Errorf("recent image %s pruned", d.ImageID)
		}
	}
	for _, id := range []string{"sha256:img:5", "sha256:foreign"} {
		if !e.rt.hasImage(id) {
			t.Errorf("%s pruned", id)
		}
	}
	for _, d := range []store.Deploy{d1, d2, failed} {
		if d.ImageID != "" && e.rt.hasImage(d.ImageID) {
			t.Errorf("old image %s kept", d.ImageID)
		}
	}
}

func TestPruneSkipsImagesInUse(t *testing.T) {
	e := setup(t)
	e.d.CountImagesKept = 1
	d1 := e.deploy(t, "img:1", nil)
	e.deploy(t, "img:2", nil)
	e.d.Wait()
	e.rt.Pull(context.Background(), "img:1", nil, nil)
	e.rt.addContainer(runtime.Container{ID: "still-running", Image: d1.ImageID, Running: true})

	if _, err := e.d.PruneImages(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !e.rt.hasImage(d1.ImageID) {
		t.Fatal("image removed although a container uses it")
	}
}

func TestRollbackAfterPruneRepulls(t *testing.T) {
	e := setup(t)
	e.d.CountImagesKept = 1
	d1 := e.deploy(t, "img:1", nil)
	e.deploy(t, "img:2", nil)
	e.d.Wait()
	if e.rt.hasImage(d1.ImageID) {
		t.Fatal("expected d1's image to be pruned after a successful deploy")
	}
	r := e.rollback(t, &d1.ID)
	if r.Status != store.StatusSucceeded || e.rt.specs[r.ContainerID].Image != d1.ImageID {
		t.Fatalf("rollback after prune = %+v", r)
	}
}
