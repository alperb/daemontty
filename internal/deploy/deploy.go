// Package deploy implements the pipeline described in ADR 0012.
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
	"github.com/alperb/daemontty/internal/health"
	"github.com/alperb/daemontty/internal/runtime"
	"github.com/alperb/daemontty/internal/store"
)

const (
	PREFIX_CONTAINER          = "dty-"
	HOST_UPSTREAM             = "127.0.0.1"
	FORMAT_LOG_TIME           = "15:04:05"
	LENGTH_CONTAINER_ID_SHORT = 12
	PREFIX_IMAGE_ID           = "sha256:"
	DURATION_RECORD_RESULT    = 10 * time.Second
	DURATION_PRUNE            = 5 * time.Minute
	// Several passes in a row, so an app that answers once and then crashes
	// never receives traffic.
	COUNT_HEALTHY_PROBES = 3
)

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

	AdminDomain   string
	AdminUpstream string

	Health         health.Prober
	HealthTimeout  time.Duration
	HealthInterval time.Duration

	// Per app, the images of this many recent successful deploys survive
	// pruning so rollback needs no registry; 0 disables pruning.
	CountImagesKept int

	locksMu sync.Mutex
	locks   map[int64]chan struct{}
	syncMu  sync.Mutex
	// Deploys hold it shared from pull to container start; pruning holds it
	// exclusively, so an image is never removed between those two steps.
	imageMu sync.RWMutex
	wg      sync.WaitGroup
}

// Callers must validate Image and Env; Run passes them to Docker as-is.
type Request struct {
	Image string
	// Set for rollbacks: the exact image and env the target deploy ran (ADR 0028).
	ImageID     string
	EnvSnapshot map[string]string
	RollbackOf  *int64
	Env         map[string]string
	Trigger     string // "api" (deploy token) or "admin"
	TokenID     *int64
}

var (
	ErrNoRollbackTarget = errors.New("nothing to roll back to: no earlier deploy went live")
	ErrNotRollbackable  = errors.New("only a deploy that went live can be rolled back to")
	ErrAlreadyLive      = errors.New("that deploy is already live")
)

// Overlapping CI pipelines queue here instead of failing.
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

// The deploy is detached from ctx: a CI client disconnecting mid-deploy must
// not leave a half-switched app.
func (d *Deployer) Start(ctx context.Context, app store.App, req Request) (store.Deploy, <-chan store.Deploy, error) {
	dep, err := d.Store.CreateDeploy(ctx, store.Deploy{
		AppID: app.ID, Image: req.Image, ImageID: req.ImageID, RollbackOf: req.RollbackOf,
		EnvOverride: req.Env, EnvSnapshot: req.EnvSnapshot, Trigger: req.Trigger, TokenID: req.TokenID,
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

func (d *Deployer) Wait() { d.wg.Wait() }

// Without targetID the target is whatever was live before the current deploy,
// so rolling back twice undoes the first rollback.
func (d *Deployer) StartRollback(ctx context.Context, app store.App, targetID *int64, req Request) (store.Deploy, <-chan store.Deploy, error) {
	var target store.Deploy
	var err error
	switch {
	case targetID != nil:
		target, err = d.Store.DeployByID(ctx, app.ID, *targetID)
		if err != nil {
			return store.Deploy{}, nil, err
		}
		if target.Status != store.StatusSucceeded {
			return store.Deploy{}, nil, ErrNotRollbackable
		}
		if app.CurrentDeployID != nil && *app.CurrentDeployID == target.ID {
			return store.Deploy{}, nil, ErrAlreadyLive
		}
	case app.CurrentDeployID == nil:
		return store.Deploy{}, nil, ErrNoRollbackTarget
	default:
		target, err = d.Store.PreviousLiveDeploy(ctx, app.ID, *app.CurrentDeployID)
		if errors.Is(err, store.ErrNotFound) {
			return store.Deploy{}, nil, ErrNoRollbackTarget
		}
		if err != nil {
			return store.Deploy{}, nil, err
		}
	}
	req.Image, req.ImageID, req.RollbackOf = target.Image, target.ImageID, &target.ID
	req.Env, req.EnvSnapshot = target.EnvOverride, target.EnvSnapshot
	return d.Start(ctx, app, req)
}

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
	fmt.Fprintf(l, time.Now().UTC().Format(FORMAT_LOG_TIME)+" "+format+"\n", args...)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sb.String()
}

func containerName(app string, deployID int64) string {
	return PREFIX_CONTAINER + app + "-" + strconv.FormatInt(deployID, 10)
}

func shortID(id string) string {
	if len(id) > LENGTH_CONTAINER_ID_SHORT {
		return id[:LENGTH_CONTAINER_ID_SHORT]
	}
	return id
}

func mergeEnv(base, override map[string]string) map[string]string {
	m := maps.Clone(base)
	if m == nil {
		m = map[string]string{}
	}
	maps.Copy(m, override)
	return m
}

func envList(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// A rollback reruns the target's exact env; anything else merges the app's
// current env with this deploy's overrides and records the result so a later
// rollback can restore it (ADR 0028).
func (d *Deployer) resolveEnv(ctx context.Context, app store.App, dep store.Deploy, log *logBuf) (map[string]string, error) {
	if dep.RollbackOf != nil && dep.EnvSnapshot != nil {
		log.printf("env restored from deploy #%d (%d vars)", *dep.RollbackOf, len(dep.EnvSnapshot))
		return dep.EnvSnapshot, nil
	}
	if dep.RollbackOf != nil {
		log.printf("warning: deploy #%d has no env snapshot; using the app's current env", *dep.RollbackOf)
	}
	stored, err := d.Store.Env(ctx, app.ID)
	if err != nil {
		return nil, fmt.Errorf("load env: %w", err)
	}
	env := mergeEnv(stored, dep.EnvOverride)
	if err := d.Store.SetDeployEnvSnapshot(ctx, app.ID, dep.ID, env); err != nil {
		return nil, fmt.Errorf("record env snapshot: %w", err)
	}
	return env, nil
}

func (d *Deployer) run(ctx context.Context, appID int64, dep store.Deploy) store.Deploy {
	log := &logBuf{}
	var newID string
	fail := func(err error) store.Deploy {
		log.printf("deploy failed: %v", err)
		if newID != "" {
			log.printf("removing new container %s; previous version keeps serving", shortID(newID))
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
	if dep.RollbackOf != nil {
		log.printf("deploy #%d of %s: rollback to deploy #%d (%s)", dep.ID, app.Name, *dep.RollbackOf, dep.Image)
	} else {
		log.printf("deploy #%d of %s: %s", dep.ID, app.Name, dep.Image)
	}

	newID, err = d.startContainer(ctx, app, dep, log)
	if err != nil {
		return fail(err)
	}
	if err := d.Store.SetDeployContainer(ctx, dep.ID, newID); err != nil {
		return fail(err)
	}
	log.printf("container %s started", shortID(newID))

	c, err := d.waitHealthy(ctx, app, newID, log)
	if err != nil {
		return fail(err)
	}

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
	newID = "" // the new container is live now; fail() must not remove it

	if app.CurrentDeployID != nil {
		if prev, err := d.Store.DeployByID(ctx, app.ID, *app.CurrentDeployID); err == nil && prev.ContainerID != "" {
			log.printf("stopping previous container %s (deploy #%d); image kept for rollback", shortID(prev.ContainerID), prev.ID)
			if err := d.RT.Remove(ctx, prev.ContainerID); err != nil {
				log.printf("warning: could not remove previous container: %v", err)
			}
		}
	}
	log.printf("deploy #%d succeeded: https://%s", dep.ID, app.Domain)
	final := d.finish(dep, store.StatusSucceeded, "", log)
	d.pruneInBackground()
	return final
}

func (d *Deployer) startContainer(ctx context.Context, app store.App, dep store.Deploy, log *logBuf) (string, error) {
	d.imageMu.RLock()
	defer d.imageMu.RUnlock()
	imageID, err := d.resolveImage(ctx, app, dep, log)
	if err != nil {
		return "", err
	}
	env, err := d.resolveEnv(ctx, app, dep, log)
	if err != nil {
		return "", err
	}
	log.printf("starting container (port %d, %d env vars)", app.Port, len(env))
	id, err := d.RT.Run(ctx, runtime.RunSpec{
		Name:  containerName(app.Name, dep.ID),
		Image: imageID,
		Env:   envList(env),
		Port:  app.Port,
		Labels: map[string]string{
			runtime.LabelManaged: "true",
			runtime.LabelApp:     app.Name,
			runtime.LabelDeploy:  strconv.FormatInt(dep.ID, 10),
		},
	})
	if err != nil {
		return "", fmt.Errorf("start container: %w", err)
	}
	return id, nil
}

// Containers are started by image ID, never by tag, so the deploy record says
// exactly what ran and a rollback can bring back exactly that (ADR 0028).
func (d *Deployer) resolveImage(ctx context.Context, app store.App, dep store.Deploy, log *logBuf) (string, error) {
	if dep.ImageID != "" {
		id, err := d.RT.ImageID(ctx, dep.ImageID)
		if err == nil {
			log.printf("using image %s already on this host", shortImageID(id))
			return id, nil
		}
		if !errors.Is(err, runtime.ErrImageNotFound) {
			return "", fmt.Errorf("inspect image: %w", err)
		}
		log.printf("image %s is no longer on this host; pulling %s", shortImageID(dep.ImageID), dep.Image)
	}
	if err := d.pull(ctx, app, dep.Image, log); err != nil {
		return "", err
	}
	id, err := d.RT.ImageID(ctx, dep.Image)
	if err != nil {
		return "", fmt.Errorf("inspect pulled image: %w", err)
	}
	if dep.ImageID != "" && id != dep.ImageID {
		return "", fmt.Errorf("%s now points to image %s, not %s; refusing to roll back to a different image",
			dep.Image, shortImageID(id), shortImageID(dep.ImageID))
	}
	if err := d.Store.SetDeployImageID(ctx, dep.ID, id); err != nil {
		return "", err
	}
	log.printf("image %s", shortImageID(id))
	return id, nil
}

func (d *Deployer) pull(ctx context.Context, app store.App, image string, log *logBuf) error {
	var auth *runtime.RegistryAuth
	if user, pass, err := d.Store.RegistryAuth(ctx, app.ID); err != nil {
		return fmt.Errorf("load registry credentials: %w", err)
	} else if user != "" {
		auth = &runtime.RegistryAuth{Username: user, Password: pass}
	}
	log.printf("pulling image")
	if err := d.RT.Pull(ctx, image, auth, log); err != nil {
		return fmt.Errorf("pull %s: %w", image, err)
	}
	return nil
}

func shortImageID(id string) string {
	return shortID(strings.TrimPrefix(id, PREFIX_IMAGE_ID))
}

func (d *Deployer) finish(dep store.Deploy, status store.DeployStatus, errMsg string, log *logBuf) store.Deploy {
	ctx, cancel := context.WithTimeout(context.Background(), DURATION_RECORD_RESULT)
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

func (d *Deployer) waitHealthy(ctx context.Context, app store.App, id string, log *logBuf) (runtime.Container, error) {
	check := "tcp connect"
	if app.HealthPath != "" {
		check = "GET " + app.HealthPath
	}
	log.printf("health check: %s, %d passes in a row within %s", check, COUNT_HEALTHY_PROBES, d.HealthTimeout)
	deadline := time.Now().Add(d.HealthTimeout)
	passes := 0
	lastErr := errors.New("container port is not published yet")
	for {
		c, err := d.RT.Inspect(ctx, id)
		if err != nil {
			return c, fmt.Errorf("inspect new container: %w", err)
		}
		// The unless-stopped policy restarts a crashing container, so a restart
		// is a crash even if the container is momentarily up again.
		if !c.Running || c.Restarts > 0 {
			return c, errors.New("new container exited during startup (check the app logs)")
		}
		if c.HostPort != 0 {
			desc, err := d.Health.Probe(ctx, health.Target{Host: HOST_UPSTREAM, Port: c.HostPort, Path: app.HealthPath, Domain: app.Domain})
			switch {
			case err == nil:
				passes++
				if passes == COUNT_HEALTHY_PROBES {
					log.printf("healthy: %s (published on %s:%d)", desc, HOST_UPSTREAM, c.HostPort)
					return c, nil
				}
			case err.Error() != lastErr.Error():
				passes = 0
				lastErr = err
				log.printf("not healthy yet: %v", err)
			default:
				passes = 0
			}
		}
		if !time.Now().Before(deadline) {
			return c, fmt.Errorf("health check failed after %s: %v", d.HealthTimeout, lastErr)
		}
		select {
		case <-ctx.Done():
			return c, ctx.Err()
		case <-time.After(d.HealthInterval):
		}
	}
}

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
	// Docker may hand out a different ephemeral host port after a restart.
	return d.syncProxy(ctx, nil)
}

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

type Status struct {
	Deploy    *store.Deploy `json:"current_deploy"`
	Running   bool          `json:"running"`
	StartedAt *time.Time    `json:"deployed_at,omitempty"`
}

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
	if c, err := d.RT.Inspect(ctx, dep.ContainerID); err == nil {
		st.Running = c.Running
	}
	return st, nil
}

// override routes an app to a container that is not committed as current yet.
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
			c, err = d.RT.Inspect(ctx, dep.ContainerID)
			if errors.Is(err, runtime.ErrNotFound) {
				d.Log.Warn("current container missing", "app", app.Name, "container", dep.ContainerID)
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		if c.HostPort == 0 {
			continue
		}
		routes = append(routes, caddy.Route{Host: app.Domain, Upstream: HOST_UPSTREAM + ":" + strconv.Itoa(c.HostPort)})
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

// Heals drift the deploy path can't see: Caddy restarting with its default
// config, or Docker restarting a container on a new ephemeral port.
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
