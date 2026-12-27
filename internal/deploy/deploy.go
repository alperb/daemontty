// Package deploy runs deploys: pull, start the new container next to the old
// one, switch Caddy to it, then retire the old container. Any failure before
// the switch leaves the previous container serving traffic.
package deploy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alperb/daemontty/internal/caddy"
	"github.com/alperb/daemontty/internal/runtime"
	"github.com/alperb/daemontty/internal/store"
)

// Proxy is the part of the Caddy client the deployer needs.
type Proxy interface {
	Load(ctx context.Context, cfg []byte, force bool) error
	Running(ctx context.Context) ([]byte, error)
}

type Deployer struct {
	Store   *store.Store
	RT      runtime.Runtime
	Proxy   Proxy
	Caddy   caddy.Options
	Timeout time.Duration
	Log     *slog.Logger

	// AdminDomain is routed to AdminUpstream (the daemon itself).
	AdminDomain   string
	AdminUpstream string

	// StartupGrace is how long a new container must stay running before the
	// traffic switch. Milestone 2 replaces this with an HTTP health check.
	StartupGrace time.Duration
	PollInterval time.Duration

	locksMu sync.Mutex
	locks   map[int64]chan struct{}
	syncMu  sync.Mutex
	wg      sync.WaitGroup
}

// Request is one deploy as asked for by CI or the admin.
type Request struct {
	Image   string            // already validated and normalised
	Env     map[string]string // per-deploy overrides, already validated
	Trigger string            // "api" (deploy token) or "admin"
	TokenID *int64
}

// lockApp serialises deploys/restarts per app. Concurrent CI pipelines queue
// rather than fail.
func (d *Deployer) lockApp(ctx context.Context, appID int64) (func(), error) {
	d.locksMu.Lock()
	if d.locks == nil {
		d.locks = map[int64]chan struct{}{}
	}
	ch, ok := d.locks[appID]
	if !ok {
		ch = make(chan struct{}, 1)
		d.locks[appID] = ch
	}
	d.locksMu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Start records a deploy and runs it in the background. The returned channel
// receives the final deploy record once it reaches a terminal state. The
// deploy is detached from ctx: a CI client disconnecting mid-deploy must not
// leave a half-switched app.
func (d *Deployer) Start(ctx context.Context, app store.App, req Request) (store.Deploy, <-chan store.Deploy, error) {
	dep, err := d.Store.CreateDeploy(ctx, store.Deploy{
		AppID: app.ID, Image: req.Image, EnvOverride: req.Env, Trigger: req.Trigger, TokenID: req.TokenID,
	})
	if err != nil {
		return store.Deploy{}, nil, err
	}
	done := make(chan store.Deploy, 1)
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), d.Timeout)
		defer cancel()
		done <- d.run(runCtx, app.ID, dep)
	}()
	return dep, done, nil
}

// Wait blocks until all in-flight deploys finish (used on shutdown).
func (d *Deployer) Wait() { d.wg.Wait() }

type logBuf struct {
	mu sync.Mutex
	sb strings.Builder
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sb.Write(p)
}

func (l *logBuf) printf(format string, args ...any) {
	fmt.Fprintf(l, time.Now().UTC().Format("15:04:05")+" "+format+"\n", args...)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sb.String()
}

func containerName(app string, deployID int64) string {
	return "dty-" + app + "-" + strconv.FormatInt(deployID, 10)
}

// envList merges stored env with per-deploy overrides (overrides win) into a
// sorted KEY=VALUE list.
func envList(base, override map[string]string) []string {
	m := maps.Clone(base)
	if m == nil {
		m = map[string]string{}
	}
	maps.Copy(m, override)
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

func (d *Deployer) run(ctx context.Context, appID int64, dep store.Deploy) store.Deploy {
	log := &logBuf{}
	var newID string
	fail := func(err error) store.Deploy {
		log.printf("deploy failed: %v", err)
		if newID != "" {
			log.printf("removing new container %.12s; previous version keeps serving", newID)
			if rerr := d.RT.Remove(context.WithoutCancel(ctx), newID); rerr != nil {
				log.printf("cleanup failed: %v", rerr)
			}
		}
		return d.finish(dep, store.StatusFailed, err.Error(), log)
	}

	unlock, err := d.lockApp(ctx, appID)
	if err != nil {
		return fail(fmt.Errorf("waiting for previous deploy: %w", err))
	}
	defer unlock()

	// Re-read the app under the lock: settings may have changed while queued.
	app, err := d.Store.AppByID(ctx, appID)
	if err != nil {
		return fail(fmt.Errorf("load app: %w", err))
	}
	log.printf("deploy #%d of %s: %s", dep.ID, app.Name, dep.Image)

	var auth *runtime.RegistryAuth
	if user, pass, err := d.Store.RegistryAuth(ctx, app.ID); err != nil {
		return fail(fmt.Errorf("load registry credentials: %w", err))
	} else if user != "" {
		auth = &runtime.RegistryAuth{Username: user, Password: pass}
	}
	log.printf("pulling image")
	if err := d.RT.Pull(ctx, dep.Image, auth, log); err != nil {
		return fail(fmt.Errorf("pull %s: %w", dep.Image, err))
	}

	env, err := d.Store.Env(ctx, app.ID)
	if err != nil {
		return fail(fmt.Errorf("load env: %w", err))
	}
	log.printf("starting container (port %d, %d env vars)", app.Port, len(env)+len(dep.EnvOverride))
	newID, err = d.RT.Run(ctx, runtime.RunSpec{
		Name:  containerName(app.Name, dep.ID),
		Image: dep.Image,
		Env:   envList(env, dep.EnvOverride),
		Port:  app.Port,
		Labels: map[string]string{
			runtime.LabelManaged: "true",
			runtime.LabelApp:     app.Name,
			runtime.LabelDeploy:  strconv.FormatInt(dep.ID, 10),
		},
	})
	if err != nil {
		return fail(fmt.Errorf("start container: %w", err))
	}
	if err := d.Store.SetDeployContainer(ctx, dep.ID, newID); err != nil {
		return fail(err)
	}
	log.printf("container %.12s started", newID)

	c, err := d.waitRunning(ctx, newID, app.Port)
	if err != nil {
		return fail(err)
	}
	log.printf("container running, published on 127.0.0.1:%d", c.HostPort)

	// Switch traffic first, then commit: if Caddy rejects the config the
	// database still points at the old container and nothing changed.
	log.printf("switching %s to the new container", app.Domain)
	if err := d.syncProxy(ctx, map[int64]runtime.Container{app.ID: c}); err != nil {
		return fail(fmt.Errorf("update proxy: %w", err))
	}
	if err := d.Store.SetCurrentDeploy(ctx, app.ID, dep.ID); err != nil {
		// Proxy already points at the new container; the reconcile loop
		// will converge the proxy back to whatever the database says.
		return fail(fmt.Errorf("record current deploy: %w", err))
	}
	newID = "" // committed: never remove it from here on

	if app.CurrentDeployID != nil {
		if prev, err := d.Store.DeployByID(ctx, app.ID, *app.CurrentDeployID); err == nil && prev.ContainerID != "" {
			log.printf("stopping previous container %.12s (deploy #%d); image kept for rollback", prev.ContainerID, prev.ID)
			if err := d.RT.Remove(ctx, prev.ContainerID); err != nil {
				log.printf("warning: could not remove previous container: %v", err)
			}
		}
	}
	log.printf("deploy #%d succeeded: https://%s", dep.ID, app.Domain)
	return d.finish(dep, store.StatusSucceeded, "", log)
}

func (d *Deployer) finish(dep store.Deploy, status store.DeployStatus, errMsg string, log *logBuf) store.Deploy {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := d.Store.FinishDeploy(ctx, dep.ID, status, errMsg, log.String()); err != nil {
		d.Log.Error("record deploy result", "deploy", dep.ID, "err", err)
	}
	final, err := d.Store.DeployByID(ctx, dep.AppID, dep.ID)
	if err != nil {
		dep.Status, dep.Error, dep.Log = status, errMsg, log.String()
		return dep
	}
	d.Log.Info("deploy finished", "deploy", dep.ID, "image", dep.Image, "status", status, "error", errMsg)
	return final
}

// waitRunning requires the container to be running with a published port for
// StartupGrace, so a crash-on-boot image never receives traffic.
func (d *Deployer) waitRunning(ctx context.Context, id string, port int) (runtime.Container, error) {
	deadline := time.Now().Add(d.StartupGrace)
	for {
		c, err := d.RT.Inspect(ctx, id, port)
		if err != nil {
			return c, fmt.Errorf("inspect new container: %w", err)
		}
		if !c.Running {
			return c, errors.New("new container exited during startup (check the app logs)")
		}
		if c.HostPort == 0 {
			return c, fmt.Errorf("container port %d is not published", port)
		}
		if !time.Now().Before(deadline) {
			return c, nil
		}
		select {
		case <-ctx.Done():
			return c, ctx.Err()
		case <-time.After(d.PollInterval):
		}
	}
}

// Restart restarts the app's current container and re-syncs the proxy (the
// ephemeral host port may change across restarts).
func (d *Deployer) Restart(ctx context.Context, app store.App) error {
	unlock, err := d.lockApp(ctx, app.ID)
	if err != nil {
		return err
	}
	defer unlock()
	app, err = d.Store.AppByID(ctx, app.ID)
	if err != nil {
		return err
	}
	if app.CurrentDeployID == nil {
		return errors.New("app has no running deploy")
	}
	dep, err := d.Store.DeployByID(ctx, app.ID, *app.CurrentDeployID)
	if err != nil {
		return err
	}
	if err := d.RT.Restart(ctx, dep.ContainerID); err != nil {
		return err
	}
	return d.syncProxy(ctx, nil)
}

// DeleteApp removes the app's running container, its database rows, and its route.
func (d *Deployer) DeleteApp(ctx context.Context, app store.App) error {
	unlock, err := d.lockApp(ctx, app.ID)
	if err != nil {
		return err
	}
	defer unlock()
	app, err = d.Store.AppByID(ctx, app.ID)
	if err != nil {
		return err
	}
	var containerID string
	if app.CurrentDeployID != nil {
		if dep, err := d.Store.DeployByID(ctx, app.ID, *app.CurrentDeployID); err == nil {
			containerID = dep.ContainerID
		}
	}
	if err := d.Store.DeleteApp(ctx, app.ID); err != nil {
		return err
	}
	if err := d.syncProxy(ctx, nil); err != nil {
		d.Log.Warn("proxy sync after delete", "app", app.Name, "err", err)
	}
	if containerID != "" {
		return d.RT.Remove(ctx, containerID)
	}
	return nil
}

// Status is the observed state of an app's current deploy.
type Status struct {
	Deploy    *store.Deploy `json:"current_deploy"`
	Running   bool          `json:"running"`
	StartedAt *time.Time    `json:"deployed_at,omitempty"`
}

// AppStatus reports the current deploy and whether its container is running.
func (d *Deployer) AppStatus(ctx context.Context, app store.App) (Status, error) {
	if app.CurrentDeployID == nil {
		return Status{}, nil
	}
	dep, err := d.Store.DeployByID(ctx, app.ID, *app.CurrentDeployID)
	if err != nil {
		return Status{}, err
	}
	dep.Log = ""
	st := Status{Deploy: &dep, StartedAt: dep.FinishedAt}
	if c, err := d.RT.Inspect(ctx, dep.ContainerID, app.Port); err == nil {
		st.Running = c.Running
	}
	return st, nil
}

// routes computes the routing table from the database and live container
// state. override substitutes a not-yet-committed container for an app.
func (d *Deployer) routes(ctx context.Context, override map[int64]runtime.Container) ([]caddy.Route, error) {
	apps, err := d.Store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	routes := []caddy.Route{{Host: d.AdminDomain, Upstream: d.AdminUpstream}}
	for _, app := range apps {
		c, ok := override[app.ID]
		if !ok {
			if app.CurrentDeployID == nil {
				continue
			}
			dep, err := d.Store.DeployByID(ctx, app.ID, *app.CurrentDeployID)
			if err != nil {
				return nil, err
			}
			c, err = d.RT.Inspect(ctx, dep.ContainerID, app.Port)
			if errors.Is(err, runtime.ErrNotFound) {
				d.Log.Warn("current container missing", "app", app.Name, "container", dep.ContainerID)
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		if c.HostPort == 0 {
			continue // stopped container: drop the route rather than proxy to a dead port
		}
		routes = append(routes, caddy.Route{Host: app.Domain, Upstream: "127.0.0.1:" + strconv.Itoa(c.HostPort)})
	}
	return routes, nil
}

func (d *Deployer) syncProxy(ctx context.Context, override map[int64]runtime.Container) error {
	d.syncMu.Lock()
	defer d.syncMu.Unlock()
	routes, err := d.routes(ctx, override)
	if err != nil {
		return err
	}
	cfg, err := caddy.Build(routes, d.Caddy)
	if err != nil {
		return err
	}
	return d.Proxy.Load(ctx, cfg, false)
}

// Reconcile makes Caddy match the database: it re-reads container ports and
// force-loads the config if Caddy is running anything else (e.g. after a
// Caddy restart or a container restart that changed its ephemeral port).
func (d *Deployer) Reconcile(ctx context.Context) error {
	d.syncMu.Lock()
	defer d.syncMu.Unlock()
	routes, err := d.routes(ctx, nil)
	if err != nil {
		return err
	}
	cfg, err := caddy.Build(routes, d.Caddy)
	if err != nil {
		return err
	}
	running, err := d.Proxy.Running(ctx)
	if err == nil && caddy.Equivalent(running, cfg) {
		return nil
	}
	return d.Proxy.Load(ctx, cfg, true)
}

// ReconcileLoop runs Reconcile every interval until ctx is done.
func (d *Deployer) ReconcileLoop(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := d.Reconcile(ctx); err != nil && ctx.Err() == nil {
			d.Log.Warn("reconcile proxy", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
