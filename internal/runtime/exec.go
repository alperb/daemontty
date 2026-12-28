package runtime

import (
	"context"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// An interactive process inside a container, attached through a TTY: reads
// return terminal output, writes are keystrokes.
type ExecSession interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Resize(ctx context.Context, cols, rows uint) error
	// Valid once the process has exited (reads return EOF).
	ExitCode(ctx context.Context) (int, error)
	Close() error
}

type dockerExec struct {
	cli *client.Client
	id  string
	hj  client.HijackedResponse
}

func (e *dockerExec) Read(p []byte) (int, error)  { return e.hj.Reader.Read(p) }
func (e *dockerExec) Write(p []byte) (int, error) { return e.hj.Conn.Write(p) }
func (e *dockerExec) Close() error                { e.hj.Close(); return nil }

func (e *dockerExec) Resize(ctx context.Context, cols, rows uint) error {
	_, err := e.cli.ExecResize(ctx, e.id, client.ExecResizeOptions{Width: cols, Height: rows})
	return err
}

func (e *dockerExec) ExitCode(ctx context.Context) (int, error) {
	res, err := e.cli.ExecInspect(ctx, e.id, client.ExecInspectOptions{})
	return res.ExitCode, err
}

func (d *Docker) Exec(ctx context.Context, id string, cmd []string, cols, rows uint) (ExecSession, error) {
	size := client.ConsoleSize{Width: cols, Height: rows}
	created, err := d.cli.ExecCreate(ctx, id, client.ExecCreateOptions{
		TTY: true, AttachStdin: true, AttachStdout: true, AttachStderr: true, Cmd: cmd, ConsoleSize: size,
	})
	if cerrdefs.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	hj, err := d.cli.ExecAttach(ctx, created.ID, client.ExecAttachOptions{TTY: true, ConsoleSize: size})
	if err != nil {
		return nil, err
	}
	return &dockerExec{cli: d.cli, id: created.ID, hj: hj.HijackedResponse}, nil
}
