package runtime

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strconv"
	"sync"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"
)

const (
	PREFIX_DOCKER_SOCKET_URL = "unix://"
	HOST_PUBLISH             = "127.0.0.1"
	// Port "0" makes Docker pick a free ephemeral host port.
	PORT_HOST_EPHEMERAL     = "0"
	SECONDS_STOP_GRACE      = 10
	DRIVER_LOG              = "json-file"
	SIZE_LOG_FILE_MAXIMUM   = "10m"
	COUNT_LOG_FILES_MAXIMUM = "3"
)

var (
	ErrNotFound      = errors.New("container not found")
	ErrImageNotFound = errors.New("image not found on this host")
	ErrImageInUse    = errors.New("image is used by a container")
)

const (
	STATE_RUNNING = "running"

	STREAM_STDOUT = "stdout"
	STREAM_STDERR = "stderr"

	SIZE_LOG_LINE_MAXIMUM = 256 << 10
	COUNT_LOG_BUFFER      = 256
)

type Docker struct {
	cli *client.Client
}

func NewDocker(pathSocket string) (*Docker, error) {
	cli, err := client.New(client.WithHost(PREFIX_DOCKER_SOCKET_URL + pathSocket))
	if err != nil {
		return nil, err
	}
	return &Docker{cli: cli}, nil
}

func (d *Docker) Ping(ctx context.Context) error {
	_, err := d.cli.Ping(ctx, client.PingOptions{})
	return err
}

func (d *Docker) Close() error { return d.cli.Close() }

func (d *Docker) Pull(ctx context.Context, image string, auth *RegistryAuth, log io.Writer) error {
	opts := client.ImagePullOptions{}
	if auth != nil {
		js, err := json.Marshal(registry.AuthConfig{Username: auth.Username, Password: auth.Password})
		if err != nil {
			return err
		}
		opts.RegistryAuth = base64.URLEncoding.EncodeToString(js)
	}
	resp, err := d.cli.ImagePull(ctx, image, opts)
	if err != nil {
		return err
	}
	defer resp.Close()
	// Docker emits a message per progress tick; keeping only status changes
	// stops a single pull from flooding the deploy log.
	last := map[string]string{}
	for msg, err := range resp.JSONMessages(ctx) {
		if err != nil {
			return err
		}
		if msg.Error != nil {
			return errors.New(msg.Error.Message)
		}
		if msg.Status == "" || last[msg.ID] == msg.Status {
			continue
		}
		last[msg.ID] = msg.Status
		if msg.ID != "" {
			fmt.Fprintf(log, "  %s: %s\n", msg.ID, msg.Status)
		} else {
			fmt.Fprintf(log, "  %s\n", msg.Status)
		}
	}
	return nil
}

func (d *Docker) ImageID(ctx context.Context, image string) (string, error) {
	res, err := d.cli.ImageInspect(ctx, image)
	if cerrdefs.IsNotFound(err) {
		return "", ErrImageNotFound
	}
	if err != nil {
		return "", err
	}
	return res.ID, nil
}

func (d *Docker) Run(ctx context.Context, spec RunSpec) (string, error) {
	port, ok := network.PortFrom(uint16(spec.Port), network.TCP)
	if !ok {
		return "", fmt.Errorf("invalid port %d", spec.Port)
	}
	cfg := &container.Config{
		Image:        spec.Image,
		Env:          spec.Env,
		Labels:       spec.Labels,
		ExposedPorts: network.PortSet{port: {}},
	}
	host := &container.HostConfig{
		// Loopback only: Caddy must be the sole way in (ADR 0010).
		PortBindings:  network.PortMap{port: {{HostIP: netip.MustParseAddr(HOST_PUBLISH), HostPort: PORT_HOST_EPHEMERAL}}},
		RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
		LogConfig: container.LogConfig{
			Type:   DRIVER_LOG,
			Config: map[string]string{"max-size": SIZE_LOG_FILE_MAXIMUM, "max-file": COUNT_LOG_FILES_MAXIMUM},
		},
	}
	res, err := d.cli.ContainerCreate(ctx, client.ContainerCreateOptions{Name: spec.Name, Config: cfg, HostConfig: host})
	if err != nil {
		return "", err
	}
	if _, err := d.cli.ContainerStart(ctx, res.ID, client.ContainerStartOptions{}); err != nil {
		_ = d.Remove(context.WithoutCancel(ctx), res.ID)
		return "", err
	}
	return res.ID, nil
}

func (d *Docker) Inspect(ctx context.Context, id string) (Container, error) {
	res, err := d.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return Container{}, ErrNotFound
	}
	if err != nil {
		return Container{}, err
	}
	c := res.Container
	out := Container{ID: c.ID, Name: c.Name}
	if c.Config != nil {
		out.Image, out.Labels = c.Config.Image, c.Config.Labels
	}
	if c.State != nil {
		out.Running = c.State.Running && !c.State.Restarting
	}
	out.Restarts = c.RestartCount
	if c.NetworkSettings != nil {
		for _, bindings := range c.NetworkSettings.Ports {
			for _, b := range bindings {
				if n, err := strconv.Atoi(b.HostPort); err == nil && b.HostIP.IsLoopback() {
					out.HostPort = n
				}
			}
		}
	}
	return out, nil
}

func (d *Docker) Remove(ctx context.Context, id string) error {
	timeout := SECONDS_STOP_GRACE
	_, err := d.cli.ContainerStop(ctx, id, client.ContainerStopOptions{Timeout: &timeout})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return err
	}
	_, err = d.cli.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true})
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	return err
}

func (d *Docker) ListManaged(ctx context.Context) ([]Container, error) {
	res, err := d.cli.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: make(client.Filters).Add("label", LabelManaged+"=true"),
	})
	if err != nil {
		return nil, err
	}
	out := make([]Container, 0, len(res.Items))
	for _, c := range res.Items {
		out = append(out, Container{ID: c.ID, Image: c.ImageID, Running: string(c.State) == STATE_RUNNING, Labels: c.Labels})
	}
	return out, nil
}

func (d *Docker) RemoveImage(ctx context.Context, id string) error {
	_, err := d.cli.ImageRemove(ctx, id, client.ImageRemoveOptions{PruneChildren: true})
	switch {
	case cerrdefs.IsNotFound(err):
		return nil
	case cerrdefs.IsConflict(err):
		return ErrImageInUse
	}
	return err
}

func (d *Docker) Logs(ctx context.Context, id string, tail int, follow bool) (<-chan LogLine, error) {
	r, err := d.cli.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Follow: follow, Tail: strconv.Itoa(tail),
	})
	if cerrdefs.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out := make(chan LogLine, COUNT_LOG_BUFFER)
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()
	var wg sync.WaitGroup
	scan := func(stream string, src io.Reader) {
		defer wg.Done()
		sc := bufio.NewScanner(src)
		sc.Buffer(make([]byte, 0, bufio.MaxScanTokenSize), SIZE_LOG_LINE_MAXIMUM)
		for sc.Scan() {
			select {
			case out <- LogLine{Stream: stream, Text: sc.Text()}:
			case <-ctx.Done():
				return
			}
		}
		io.Copy(io.Discard, src)
	}
	wg.Add(2)
	go scan(STREAM_STDOUT, stdoutR)
	go scan(STREAM_STDERR, stderrR)
	go func() {
		// Containers are created without a TTY, so Docker multiplexes
		// stdout and stderr into one framed stream.
		_, err := stdcopy.StdCopy(stdoutW, stderrW, r)
		r.Close()
		stdoutW.CloseWithError(err)
		stderrW.CloseWithError(err)
		wg.Wait()
		close(out)
	}()
	return out, nil
}

func (d *Docker) Restart(ctx context.Context, id string) error {
	timeout := SECONDS_STOP_GRACE
	_, err := d.cli.ContainerRestart(ctx, id, client.ContainerRestartOptions{Timeout: &timeout})
	if cerrdefs.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}
