// Package runtime keeps the container interface narrow so the deploy state
// machine can be tested against a fake.
package runtime

import (
	"context"
	"io"
)

const (
	LabelManaged = "dty.managed"
	LabelApp     = "dty.app"
	LabelDeploy  = "dty.deploy"
)

type RegistryAuth struct {
	Username string
	Password string
}

type RunSpec struct {
	Name   string
	Image  string
	Env    []string // KEY=VALUE
	Port   int      // published on 127.0.0.1 with an ephemeral host port
	Labels map[string]string
}

type Container struct {
	ID       string
	Name     string
	Image    string
	Running  bool
	Restarts int
	HostPort int // 0 when the container is stopped
	Labels   map[string]string
}

type LogLine struct {
	Stream string // STREAM_STDOUT or STREAM_STDERR
	Text   string
}

type Runtime interface {
	Pull(ctx context.Context, image string, auth *RegistryAuth, log io.Writer) error
	// Accepts a reference or an ID; returns ErrImageNotFound if the image is
	// not on this host.
	ImageID(ctx context.Context, image string) (string, error)
	Run(ctx context.Context, spec RunSpec) (string, error)
	// Returns ErrNotFound if the container does not exist.
	Inspect(ctx context.Context, id string) (Container, error)
	// Removing a missing container is not an error.
	Remove(ctx context.Context, id string) error
	Restart(ctx context.Context, id string) error
	// Every container carrying LabelManaged, stopped ones included.
	ListManaged(ctx context.Context) ([]Container, error)
	// Removing a missing image is not an error; ErrImageInUse when a
	// container still uses it (never forced).
	RemoveImage(ctx context.Context, id string) error
	// The channel closes when the logs end, or when ctx is done while following.
	Logs(ctx context.Context, id string, tail int, follow bool) (<-chan LogLine, error)
	Exec(ctx context.Context, id string, cmd []string, cols, rows uint) (ExecSession, error)
}
