package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strconv"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"
)

var ErrNotFound = errors.New("container not found")

// Docker implements Runtime with the official Docker Engine API client.
type Docker struct {
	cli *client.Client
}

// NewDocker connects to host ("" = DOCKER_HOST or the default socket).
func NewDocker(host string) (*Docker, error) {
	opts := []client.Opt{client.FromEnv}
	if host != "" {
		opts = append(opts, client.WithHost(host))
	}
	cli, err := client.New(opts...)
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
	// Docker streams one JSON message per layer update; log only status
	// transitions (not byte-level progress) so deploy logs stay readable.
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
		// Publish only on loopback with an ephemeral host port: Caddy is the
		// only way in from the outside (ADR 0010).
		PortBindings:  network.PortMap{port: {{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: "0"}}},
		RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
		LogConfig: container.LogConfig{
			Type:   "json-file",
			Config: map[string]string{"max-size": "10m", "max-file": "3"},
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

func (d *Docker) Inspect(ctx context.Context, id string, port int) (Container, error) {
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
		out.Running = c.State.Running
	}
	if p, ok := network.PortFrom(uint16(port), network.TCP); ok && c.NetworkSettings != nil {
		for _, b := range c.NetworkSettings.Ports[p] {
			if n, err := strconv.Atoi(b.HostPort); err == nil && b.HostIP.IsLoopback() {
				out.HostPort = n
				break
			}
		}
	}
	return out, nil
}

func (d *Docker) Remove(ctx context.Context, id string) error {
	timeout := 10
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

func (d *Docker) Restart(ctx context.Context, id string) error {
	timeout := 10
	_, err := d.cli.ContainerRestart(ctx, id, client.ContainerRestartOptions{Timeout: &timeout})
	if cerrdefs.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}
