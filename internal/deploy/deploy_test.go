package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alperb/daemontty/internal/caddy"
	"github.com/alperb/daemontty/internal/health"
	"github.com/alperb/daemontty/internal/runtime"
	"github.com/alperb/daemontty/internal/secrets"
	"github.com/alperb/daemontty/internal/store"
)

type fakeRT struct {
	mu          sync.Mutex
	containers  map[string]*runtime.Container
	specs       map[string]runtime.RunSpec
	nextPort    int
	pullErr     error
	exitOnRun   bool
	restartLoop bool
	inFlight    int
	maxFlight   int
	pullDelay   time.Duration
	removed     []string
	authSeen    *runtime.RegistryAuth
	pulls       int
	// images maps a tag to the image ID it resolves to on this host; present
	// holds every image ID on the host, because Docker keeps an image after
	// its tag moves on.
	images  map[string]string
	present map[string]bool
	// registry is what a pull of a tag would fetch; defaults to "sha256:"+tag.
	registry map[string]string
}

func newFakeRT() *fakeRT {
	return &fakeRT{
		containers: map[string]*runtime.Container{}, specs: map[string]runtime.RunSpec{}, nextPort: 40000,
		images: map[string]string{}, present: map[string]bool{}, registry: map[string]string{},
	}
}

func (f *fakeRT) Pull(ctx context.Context, image string, auth *runtime.RegistryAuth, log io.Writer) error {
	f.mu.Lock()
	f.inFlight++
	f.pulls++
	f.maxFlight = max(f.maxFlight, f.inFlight)
	f.authSeen = auth
	err, delay := f.pullErr, f.pullDelay
	f.mu.Unlock()
	time.Sleep(delay)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inFlight--
	if err == nil {
		id, ok := f.registry[image]
		if !ok {
			id = "sha256:" + image
		}
		f.images[image] = id
		f.present[id] = true
	}
	return err
}

func (f *fakeRT) ImageID(ctx context.Context, image string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.images[image]; ok && f.present[id] {
		return id, nil
	}
	if f.present[image] {
		return image, nil
	}
	return "", runtime.ErrImageNotFound
}

func (f *fakeRT) ListManaged(ctx context.Context) ([]runtime.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []runtime.Container
	for _, c := range f.containers {
		if c.Labels[runtime.LabelManaged] == "true" {
			out = append(out, *c)
		}
	}
	return out, nil
}

func (f *fakeRT) Logs(ctx context.Context, id string, tail int, follow bool) (<-chan runtime.LogLine, error) {
	ch := make(chan runtime.LogLine)
	close(ch)
	return ch, nil
}

func (f *fakeRT) Exec(ctx context.Context, id string, cmd []string, cols, rows uint) (runtime.ExecSession, error) {
	return nil, runtime.ErrNotFound
}

func (f *fakeRT) RemoveImage(ctx context.Context, id string) error {
	f.mu.Lock()
	for _, c := range f.containers {
		if c.Image == id {
			f.mu.Unlock()
			return runtime.ErrImageInUse
		}
	}
	f.mu.Unlock()
	f.dropImage(id)
	return nil
}

func (f *fakeRT) dropImage(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.present, id)
	for tag, v := range f.images {
		if v == id {
			delete(f.images, tag)
		}
	}
}

func (f *fakeRT) Run(ctx context.Context, spec runtime.RunSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := fmt.Sprintf("c%d", len(f.specs)+1)
	f.nextPort++
	f.containers[id] = &runtime.Container{ID: id, Name: spec.Name, Image: spec.Image, Running: !f.exitOnRun, Restarts: restarts(f.restartLoop), HostPort: f.nextPort, Labels: spec.Labels}
	f.specs[id] = spec
	return id, nil
}

func (f *fakeRT) Inspect(ctx context.Context, id string) (runtime.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.containers[id]
	if !ok {
		return runtime.Container{}, runtime.ErrNotFound
	}
	out := *c
	if !out.Running {
		out.HostPort = 0
	}
	return out, nil
}

func (f *fakeRT) Remove(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.containers, id)
	f.removed = append(f.removed, id)
	return nil
}

func (f *fakeRT) Restart(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.containers[id]
	if !ok {
		return runtime.ErrNotFound
	}
	f.nextPort++
	c.HostPort, c.Running = f.nextPort, true
	return nil
}

func (f *fakeRT) running() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for id, c := range f.containers {
		if c.Running {
			ids = append(ids, id)
		}
	}
	return ids
}

type fakeProxy struct {
	mu      sync.Mutex
	cfg     []byte
	loads   int
	loadErr error
}

func (p *fakeProxy) Load(ctx context.Context, cfg []byte, force bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loadErr != nil {
		return p.loadErr
	}
	p.cfg, p.loads = cfg, p.loads+1
	return nil
}

func (p *fakeProxy) Running(ctx context.Context) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg, nil
}

func (p *fakeProxy) routesTo(host string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var cfg struct {
		Apps struct {
			HTTP struct {
				Servers map[string]struct {
					Routes []struct {
						Match  []struct{ Host []string }
						Handle []struct{ Upstreams []struct{ Dial string } }
					}
				}
			}
		}
	}
	if json.Unmarshal(p.cfg, &cfg) != nil {
		return ""
	}
	for _, r := range cfg.Apps.HTTP.Servers["dty"].Routes {
		if len(r.Match) > 0 && len(r.Match[0].Host) > 0 && r.Match[0].Host[0] == host {
			return r.Handle[0].Upstreams[0].Dial
		}
	}
	return ""
}

// fakeProber answers from a script: each probe pops the next result; once the
// script runs out it keeps returning the last one.
type fakeProber struct {
	mu      sync.Mutex
	script  []error
	targets []health.Target
}

func (p *fakeProber) Probe(_ context.Context, t health.Target) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.targets = append(p.targets, t)
	if len(p.script) == 0 {
		return "ok", nil
	}
	err := p.script[0]
	if len(p.script) > 1 {
		p.script = p.script[1:]
	}
	if err != nil {
		return "", err
	}
	return "ok", nil
}

func (p *fakeProber) set(script ...error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.script, p.targets = script, nil
}

type env struct {
	d      *Deployer
	st     *store.Store
	rt     *fakeRT
	proxy  *fakeProxy
	health *fakeProber
	app    store.App
}

func setup(t *testing.T) *env {
	t.Helper()
	box, _ := secrets.NewBox(bytes.Repeat([]byte{3}, 32))
	st, err := store.Open(filepath.Join(t.TempDir(), "d.db"), box)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	app, err := st.CreateApp(context.Background(), store.App{Name: "web", Domain: "web.example.com", Port: 8080})
	if err != nil {
		t.Fatal(err)
	}
	rt, proxy, prober := newFakeRT(), &fakeProxy{}, &fakeProber{}
	d := &Deployer{
		Store: st, RT: rt, Proxy: proxy, Caddy: caddy.Options{Listen: ":443"},
		Timeout: 10 * time.Second, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		AdminDomain: "deploy.example.com", AdminUpstream: "127.0.0.1:8080",
		Health: prober, HealthTimeout: 200 * time.Millisecond, HealthInterval: time.Millisecond,
	}
	return &env{d: d, st: st, rt: rt, proxy: proxy, health: prober, app: app}
}

func (e *env) deploy(t *testing.T, image string, override map[string]string) store.Deploy {
	t.Helper()
	_, done, err := e.d.Start(context.Background(), e.app, Request{Image: image, Env: override, Trigger: "api"})
	if err != nil {
		t.Fatal(err)
	}
	return <-done
}

func (e *env) current(t *testing.T) *int64 {
	t.Helper()
	a, err := e.st.AppByID(context.Background(), e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a.CurrentDeployID
}

func TestDeploySuccessThenReplace(t *testing.T) {
	e := setup(t)
	d1 := e.deploy(t, "img:1", nil)
	if d1.Status != store.StatusSucceeded || d1.ContainerID != "c1" {
		t.Fatalf("d1 = %+v", d1)
	}
	if cur := e.current(t); cur == nil || *cur != d1.ID {
		t.Fatal("d1 not current")
	}
	if got := e.proxy.routesTo("web.example.com"); got != "127.0.0.1:40001" {
		t.Fatalf("route = %q", got)
	}
	if got := e.proxy.routesTo("deploy.example.com"); got != "127.0.0.1:8080" {
		t.Fatalf("admin route = %q", got)
	}

	d2 := e.deploy(t, "img:2", nil)
	if d2.Status != store.StatusSucceeded {
		t.Fatalf("d2 = %+v", d2)
	}
	if cur := e.current(t); *cur != d2.ID {
		t.Fatal("d2 not current")
	}
	if got := e.proxy.routesTo("web.example.com"); got != "127.0.0.1:40002" {
		t.Fatalf("route after d2 = %q", got)
	}
	if r := e.rt.running(); len(r) != 1 || r[0] != "c2" {
		t.Fatalf("running = %v (old container should be gone)", r)
	}
	if !strings.Contains(d2.Log, "image kept for rollback") {
		t.Fatalf("log: %s", d2.Log)
	}
	if name := e.rt.specs["c2"].Name; name != "dty-web-2" {
		t.Fatalf("container name %q", name)
	}
}

func TestPullFailureKeepsOldVersion(t *testing.T) {
	e := setup(t)
	d1 := e.deploy(t, "img:1", nil)
	e.rt.pullErr = errors.New("manifest unknown")
	d2 := e.deploy(t, "img:missing", nil)
	if d2.Status != store.StatusFailed || !strings.Contains(d2.Error, "manifest unknown") {
		t.Fatalf("d2 = %+v", d2)
	}
	if *e.current(t) != d1.ID || e.proxy.routesTo("web.example.com") != "127.0.0.1:40001" {
		t.Fatal("old version no longer serving")
	}
	if len(e.rt.specs) != 1 {
		t.Fatal("a container was created despite pull failure")
	}
}

func TestCrashOnBootIsNotSwitchedTo(t *testing.T) {
	e := setup(t)
	d1 := e.deploy(t, "img:1", nil)
	loads := e.proxy.loads
	e.rt.exitOnRun = true
	d2 := e.deploy(t, "img:broken", nil)
	if d2.Status != store.StatusFailed || !strings.Contains(d2.Error, "exited during startup") {
		t.Fatalf("d2 = %+v", d2)
	}
	if *e.current(t) != d1.ID {
		t.Fatal("current switched to crashed deploy")
	}
	if e.proxy.loads != loads {
		t.Fatal("proxy reloaded for a failed deploy")
	}
	if r := e.rt.running(); len(r) != 1 || r[0] != "c1" {
		t.Fatalf("running = %v", r)
	}
	if _, ok := e.rt.containers["c2"]; ok {
		t.Fatal("crashed container not cleaned up")
	}
}

func restarts(loop bool) int {
	if loop {
		return 1
	}
	return 0
}

func TestRestartLoopIsACrash(t *testing.T) {
	e := setup(t)
	d1 := e.deploy(t, "img:1", nil)
	e.rt.restartLoop = true
	d2 := e.deploy(t, "img:flapping", nil)
	if d2.Status != store.StatusFailed || !strings.Contains(d2.Error, "exited during startup") {
		t.Fatalf("d2 = %+v", d2)
	}
	if *e.current(t) != d1.ID {
		t.Fatal("switched to a restart-looping container")
	}
}

func TestProxyFailureKeepsOldVersion(t *testing.T) {
	e := setup(t)
	d1 := e.deploy(t, "img:1", nil)
	e.proxy.loadErr = errors.New("caddy down")
	d2 := e.deploy(t, "img:2", nil)
	if d2.Status != store.StatusFailed || !strings.Contains(d2.Error, "caddy down") {
		t.Fatalf("d2 = %+v", d2)
	}
	if *e.current(t) != d1.ID {
		t.Fatal("current switched although proxy update failed")
	}
	if r := e.rt.running(); len(r) != 1 || r[0] != "c1" {
		t.Fatalf("running = %v", r)
	}
}

func TestEnvMergeAndRegistryAuth(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.st.ReplaceEnv(ctx, e.app.ID, map[string]string{"A": "stored", "B": "stored"})
	e.st.SetRegistryAuth(ctx, e.app.ID, "gitlab+deploy-token-1", "pw")
	d := e.deploy(t, "img:1", map[string]string{"B": "override", "C": "new"})
	if d.Status != store.StatusSucceeded {
		t.Fatalf("%+v", d)
	}
	got := strings.Join(e.rt.specs["c1"].Env, ",")
	if got != "A=stored,B=override,C=new" {
		t.Fatalf("env = %s", got)
	}
	if e.rt.authSeen == nil || e.rt.authSeen.Username != "gitlab+deploy-token-1" || e.rt.authSeen.Password != "pw" {
		t.Fatalf("auth = %+v", e.rt.authSeen)
	}
	if strings.Contains(d.Log, "override") || strings.Contains(d.Log, "stored") {
		t.Fatal("env values leaked into deploy log")
	}
	stored, _ := e.st.Env(ctx, e.app.ID)
	if stored["B"] != "stored" || stored["C"] != "" {
		t.Fatalf("stored env changed: %v", stored)
	}
}

func TestConcurrentDeploysAreSerialised(t *testing.T) {
	e := setup(t)
	e.rt.pullDelay = 20 * time.Millisecond
	var wg sync.WaitGroup
	results := make([]store.Deploy, 4)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, done, err := e.d.Start(context.Background(), e.app, Request{Image: fmt.Sprintf("img:%d", i), Trigger: "api"})
			if err != nil {
				t.Error(err)
				return
			}
			results[i] = <-done
		}()
	}
	wg.Wait()
	for _, r := range results {
		if r.Status != store.StatusSucceeded {
			t.Fatalf("deploy failed: %+v", r)
		}
	}
	if e.rt.maxFlight != 1 {
		t.Fatalf("%d deploys of one app ran concurrently", e.rt.maxFlight)
	}
	if len(e.rt.running()) != 1 {
		t.Fatalf("running = %v", e.rt.running())
	}
}

func TestRestartAndReconcile(t *testing.T) {
	e := setup(t)
	e.deploy(t, "img:1", nil)
	ctx := context.Background()
	if err := e.d.Restart(ctx, e.app); err != nil {
		t.Fatal(err)
	}
	// Fake restart moves the container to a new ephemeral port.
	if got := e.proxy.routesTo("web.example.com"); got != "127.0.0.1:40002" {
		t.Fatalf("route after restart = %q", got)
	}
	// Simulate Caddy restarting with an empty config: reconcile must restore it.
	e.proxy.cfg = []byte(`{}`)
	if err := e.d.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.proxy.routesTo("web.example.com"); got != "127.0.0.1:40002" {
		t.Fatalf("route after reconcile = %q", got)
	}
	loads := e.proxy.loads
	e.d.Reconcile(ctx)
	if e.proxy.loads != loads {
		t.Fatal("reconcile reloaded an up-to-date config")
	}
}

func TestPortChangeKeepsRouteUntilNextDeploy(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.deploy(t, "img:1", nil)
	app, _ := e.st.AppByID(ctx, e.app.ID)
	app.Port = 9999
	if _, err := e.st.UpdateApp(ctx, app); err != nil {
		t.Fatal(err)
	}
	e.proxy.cfg = []byte(`{}`)
	if err := e.d.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.proxy.routesTo("web.example.com"); got != "127.0.0.1:40001" {
		t.Fatalf("route after port change = %q", got)
	}
}

func TestHealthCheckGatesTraffic(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	app, _ := e.st.AppByID(ctx, e.app.ID)
	app.HealthPath = "/healthz"
	e.st.UpdateApp(ctx, app)

	e.health.set(errors.New("GET /healthz: connection refused"), errors.New("GET /healthz returned 503"), nil)
	d1 := e.deploy(t, "img:1", nil)
	if d1.Status != store.StatusSucceeded {
		t.Fatalf("d1 = %+v", d1)
	}
	if !strings.Contains(d1.Log, "not healthy yet: GET /healthz: connection refused") || !strings.Contains(d1.Log, "returned 503") || !strings.Contains(d1.Log, "healthy: ok") {
		t.Fatalf("log:\n%s", d1.Log)
	}
	got := e.health.targets[len(e.health.targets)-1]
	if got.Host != HOST_UPSTREAM || got.Port != 40001 || got.Path != "/healthz" || got.Domain != "web.example.com" {
		t.Fatalf("probe target = %+v", got)
	}

	e.health.set(errors.New("GET /healthz returned 500"))
	loads := e.proxy.loads
	d2 := e.deploy(t, "img:unhealthy", nil)
	if d2.Status != store.StatusFailed || !strings.Contains(d2.Error, "health check failed") || !strings.Contains(d2.Error, "returned 500") {
		t.Fatalf("d2 = %+v", d2)
	}
	if *e.current(t) != d1.ID || e.proxy.loads != loads {
		t.Fatal("traffic switched to an unhealthy container")
	}
	if _, ok := e.rt.containers[d2.ContainerID]; ok {
		t.Fatal("unhealthy container not removed")
	}
	if strings.Count(d2.Log, "not healthy yet") != 1 {
		t.Fatalf("repeated identical errors should be logged once:\n%s", d2.Log)
	}
}

func TestHealthNeedsConsecutivePasses(t *testing.T) {
	e := setup(t)
	flap := errors.New("flapping")
	e.health.set(nil, nil, flap, nil, nil, flap, nil, nil, nil)
	d := e.deploy(t, "img:1", nil)
	if d.Status != store.StatusSucceeded {
		t.Fatalf("%+v", d)
	}
	if n := len(e.health.targets); n != 9 {
		t.Fatalf("expected success only on the 3rd pass in a row (probe 9), took %d probes", n)
	}
}

func TestNoHealthPathUsesTCP(t *testing.T) {
	e := setup(t)
	e.deploy(t, "img:1", nil)
	if got := e.health.targets[0]; got.Path != "" {
		t.Fatalf("expected a TCP probe, got %+v", got)
	}
}

func (e *env) rollback(t *testing.T, target *int64) store.Deploy {
	t.Helper()
	app, err := e.st.AppByID(context.Background(), e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, done, err := e.d.StartRollback(context.Background(), app, target, Request{Trigger: "api"})
	if err != nil {
		t.Fatal(err)
	}
	return <-done
}

func (e *env) setEnv(t *testing.T, env map[string]string) {
	t.Helper()
	if err := e.st.ReplaceEnv(context.Background(), e.app.ID, env); err != nil {
		t.Fatal(err)
	}
}

func TestRollbackRestoresExactImageAndEnv(t *testing.T) {
	e := setup(t)
	e.setEnv(t, map[string]string{"DB_URL": "old"})
	d1 := e.deploy(t, "app:latest", map[string]string{"FLAG": "x"})
	if d1.ImageID != "sha256:app:latest" {
		t.Fatalf("image ID not recorded: %+v", d1)
	}

	// The tag moves and the env is renamed before the next deploy.
	e.rt.registry["app:latest"] = "sha256:newer"
	e.setEnv(t, map[string]string{"DATABASE_URL": "new"})
	d2 := e.deploy(t, "app:latest", nil)
	if d2.ImageID != "sha256:newer" {
		t.Fatalf("d2 = %+v", d2)
	}

	pulls := e.rt.pulls
	r := e.rollback(t, nil)
	if r.Status != store.StatusSucceeded || r.RollbackOf == nil || *r.RollbackOf != d1.ID {
		t.Fatalf("rollback = %+v", r)
	}
	if e.rt.pulls != pulls {
		t.Fatal("rollback pulled although the image was on the host")
	}
	spec := e.rt.specs[r.ContainerID]
	if spec.Image != d1.ImageID {
		t.Fatalf("rolled back to image %q, want %q", spec.Image, d1.ImageID)
	}
	if got := strings.Join(spec.Env, ","); got != "DB_URL=old,FLAG=x" {
		t.Fatalf("rollback env = %s", got)
	}
	if *e.current(t) != r.ID || !strings.Contains(r.Log, "env restored from deploy #1") {
		t.Fatalf("current=%d log:\n%s", *e.current(t), r.Log)
	}
	stored, _ := e.st.Env(context.Background(), e.app.ID)
	if stored["DATABASE_URL"] != "new" || stored["DB_URL"] != "" {
		t.Fatalf("rollback must not rewrite the app's stored env: %v", stored)
	}
}

func TestRollbackTwiceUndoesTheRollback(t *testing.T) {
	e := setup(t)
	e.deploy(t, "img:1", nil)
	d2 := e.deploy(t, "img:2", nil)
	e.rollback(t, nil)
	r2 := e.rollback(t, nil)
	if r2.Status != store.StatusSucceeded || *r2.RollbackOf != d2.ID || e.rt.specs[r2.ContainerID].Image != d2.ImageID {
		t.Fatalf("second rollback = %+v", r2)
	}
}

func TestRollbackRepullsMissingImageOnlyIfUnchanged(t *testing.T) {
	e := setup(t)
	d1 := e.deploy(t, "img:1", nil)
	e.deploy(t, "img:2", nil)

	e.rt.dropImage(d1.ImageID)
	r := e.rollback(t, nil)
	if r.Status != store.StatusSucceeded || e.rt.specs[r.ContainerID].Image != d1.ImageID {
		t.Fatalf("repull rollback = %+v", r)
	}

	live := *e.current(t)
	e.rt.dropImage(d1.ImageID)
	e.rt.registry["img:1"] = "sha256:tampered"
	bad := e.rollback(t, &d1.ID)
	if bad.Status != store.StatusFailed || !strings.Contains(bad.Error, "refusing to roll back to a different image") {
		t.Fatalf("moved tag = %+v", bad)
	}
	if *e.current(t) != live {
		t.Fatal("a refused rollback changed what is live")
	}
}

func TestRollbackTargetErrors(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	start := func(target *int64) error {
		app, _ := e.st.AppByID(ctx, e.app.ID)
		_, _, err := e.d.StartRollback(ctx, app, target, Request{Trigger: "api"})
		return err
	}
	if err := start(nil); !errors.Is(err, ErrNoRollbackTarget) {
		t.Fatalf("never deployed: %v", err)
	}
	d1 := e.deploy(t, "img:1", nil)
	if err := start(nil); !errors.Is(err, ErrNoRollbackTarget) {
		t.Fatalf("single deploy: %v", err)
	}
	if err := start(&d1.ID); !errors.Is(err, ErrAlreadyLive) {
		t.Fatalf("target is live: %v", err)
	}
	e.rt.pullErr = errors.New("nope")
	failed := e.deploy(t, "img:broken", nil)
	e.rt.pullErr = nil
	if err := start(&failed.ID); !errors.Is(err, ErrNotRollbackable) {
		t.Fatalf("failed target: %v", err)
	}
	missing := int64(999)
	if err := start(&missing); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown target: %v", err)
	}
}

func TestRollbackGoesThroughHealthGate(t *testing.T) {
	e := setup(t)
	e.deploy(t, "img:1", nil)
	d2 := e.deploy(t, "img:2", nil)
	e.health.set(errors.New("GET / returned 500"))
	r := e.rollback(t, nil)
	if r.Status != store.StatusFailed || !strings.Contains(r.Error, "health check failed") {
		t.Fatalf("unhealthy rollback = %+v", r)
	}
	if *e.current(t) != d2.ID {
		t.Fatal("unhealthy rollback took traffic")
	}
}

func TestDeleteAppRemovesContainerAndRoute(t *testing.T) {
	e := setup(t)
	e.deploy(t, "img:1", nil)
	if err := e.d.DeleteApp(context.Background(), e.app); err != nil {
		t.Fatal(err)
	}
	if len(e.rt.running()) != 0 {
		t.Fatal("container still running")
	}
	if e.proxy.routesTo("web.example.com") != "" {
		t.Fatal("route still present")
	}
}
