// Package runtime is the narrow container interface the deployer needs, with
// a Docker Engine implementation. Keeping it narrow lets the deploy state
// machine be tested against a fake.
package runtime

import (
	"context"
	"io"
)

// Labels set on every container DaemonTTY manages.
const (
	LabelManaged = "dty.managed"
	LabelApp     = "dty.app"
	LabelDeploy  = "dty.deploy"
)

// RegistryAuth holds pull credentials for a private registry.
type RegistryAuth struct {
	Username string
	Password string
}

// RunSpec describes a container to create and start.
type RunSpec struct {
	Name   string
	Image  string
	Env    []string // KEY=VALUE
	Port   int      // container TCP port, published on 127.0.0.1:<ephemeral>
	Labels map[string]string
}

// Container is the observed state of a managed container.
type Container struct {
	ID       string
	Name     string
	Image    string
	Running  bool
	HostPort int // host port bound on 127.0.0.1 for the app port; 0 if none
	Labels   map[string]string
}

type Runtime interface {
	// Pull pulls image, writing human-readable progress to log.
	Pull(ctx context.Context, image string, auth *RegistryAuth, log io.Writer) error
	// Run creates and starts a container and returns its ID.
	Run(ctx context.Context, spec RunSpec) (string, error)
	// Inspect returns a container's state; ErrNotFound if it does not exist.
	Inspect(ctx context.Context, id string, port int) (Container, error)
	// Remove stops (with a grace period) and removes a container. Missing is not an error.
	Remove(ctx context.Context, id string) error
	// Restart restarts a container in place.
	Restart(ctx context.Context, id string) error
}
