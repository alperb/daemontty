// Package config defines dtyd's flags, each with a DTY_* env source so systemd's
// EnvironmentFile can configure the daemon (ADRs 0005, 0016, 0023).
package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/alperb/daemontty/internal/validate"
)

const (
	PREFIX_ENV = "DTY_"

	NAME_FILE_DATABASE = "daemontty.db"
	NAME_FILE_KEY      = "secret.key"

	FLAG_PATH_DATA_DIR            = "path-data-dir"
	FLAG_HOST_LISTEN              = "host-listen"
	FLAG_DOMAIN_ADMIN             = "domain-admin"
	FLAG_URL_CADDY_ADMIN          = "url-caddy-admin"
	FLAG_HOST_CADDY_LISTEN        = "host-caddy-listen"
	FLAG_EMAIL_ACME               = "email-acme"
	FLAG_PATH_DOCKER_SOCKET       = "path-docker-socket"
	FLAG_DURATION_DEPLOY_TIMEOUT  = "duration-deploy-timeout"
	FLAG_DURATION_HEALTH_TIMEOUT  = "duration-health-timeout"
	FLAG_DURATION_HEALTH_INTERVAL = "duration-health-interval"
	FLAG_COUNT_IMAGES_KEPT        = "count-images-kept"
	FLAG_ENABLE_WEB_SHELL         = "enable-web-shell"

	DEFAULT_PATH_DATA_DIR            = "/var/lib/daemontty"
	DEFAULT_HOST_LISTEN              = "127.0.0.1:8080"
	DEFAULT_URL_CADDY_ADMIN          = "http://127.0.0.1:2019"
	DEFAULT_HOST_CADDY_LISTEN        = ":443"
	DEFAULT_PATH_DOCKER_SOCKET       = "/var/run/docker.sock"
	DEFAULT_DURATION_DEPLOY          = 10 * time.Minute
	MINIMUM_DURATION_DEPLOY          = 10 * time.Second
	DEFAULT_DURATION_HEALTH_TIMEOUT  = time.Minute
	DEFAULT_DURATION_HEALTH_INTERVAL = time.Second
	DEFAULT_COUNT_IMAGES_KEPT        = 5
	MINIMUM_COUNT_IMAGES_KEPT        = 1
)

type Config struct {
	PathDataDir string
	// Keep on loopback: Caddy terminates TLS for DomainAdmin and proxies here.
	HostListen            string
	DomainAdmin           string
	URLCaddyAdmin         string
	HostCaddyListen       string
	EmailACME             string
	PathDockerSocket      string
	DurationDeployTimeout time.Duration
	// Must fit inside DurationDeployTimeout together with the image pull.
	DurationHealthTimeout  time.Duration
	DurationHealthInterval time.Duration
	CountImagesKept        int
	EnableWebShell         bool
}

func (c Config) PathDatabase() string { return filepath.Join(c.PathDataDir, NAME_FILE_DATABASE) }
func (c Config) PathKey() string      { return filepath.Join(c.PathDataDir, NAME_FILE_KEY) }

// "path-data-dir" -> DTY_PATH_DATA_DIR, so a flag and its env var can't drift apart.
func envName(flag string) string {
	b := []byte(flag)
	for i, c := range b {
		switch {
		case c == '-':
			b[i] = '_'
		case c >= 'a' && c <= 'z':
			b[i] = c - 'a' + 'A'
		}
	}
	return PREFIX_ENV + string(b)
}

func stringFlag(name, value, usage string) *cli.StringFlag {
	return &cli.StringFlag{Name: name, Value: value, Usage: usage, Sources: cli.EnvVars(envName(name))}
}

func FlagPathDataDir() cli.Flag {
	return stringFlag(FLAG_PATH_DATA_DIR, DEFAULT_PATH_DATA_DIR, "directory holding the database and encryption key")
}

func ServeFlags() []cli.Flag {
	return []cli.Flag{
		FlagPathDataDir(),
		stringFlag(FLAG_HOST_LISTEN, DEFAULT_HOST_LISTEN, "host:port the dtyd HTTP server binds; keep on loopback behind Caddy"),
		stringFlag(FLAG_DOMAIN_ADMIN, "", "public domain for the web tty and deploy API, e.g. deploy.example.com"),
		stringFlag(FLAG_URL_CADDY_ADMIN, DEFAULT_URL_CADDY_ADMIN, "URL of Caddy's admin API"),
		stringFlag(FLAG_HOST_CADDY_LISTEN, DEFAULT_HOST_CADDY_LISTEN, "host:port Caddy's HTTPS server listens on"),
		stringFlag(FLAG_EMAIL_ACME, "", "email for the Let's Encrypt account (optional)"),
		stringFlag(FLAG_PATH_DOCKER_SOCKET, DEFAULT_PATH_DOCKER_SOCKET, "path of the Docker engine's unix socket"),
		durationFlag(FLAG_DURATION_DEPLOY_TIMEOUT, DEFAULT_DURATION_DEPLOY, "maximum duration of one deploy, e.g. 10m"),
		durationFlag(FLAG_DURATION_HEALTH_TIMEOUT, DEFAULT_DURATION_HEALTH_TIMEOUT, "how long a new container may take to become healthy before the deploy fails"),
		durationFlag(FLAG_DURATION_HEALTH_INTERVAL, DEFAULT_DURATION_HEALTH_INTERVAL, "pause between health probes"),
		&cli.IntFlag{
			Name: FLAG_COUNT_IMAGES_KEPT, Value: DEFAULT_COUNT_IMAGES_KEPT,
			Usage:   "per app, keep the images of this many recent successful deploys so rollback needs no registry",
			Sources: cli.EnvVars(envName(FLAG_COUNT_IMAGES_KEPT)),
		},
		&cli.BoolFlag{
			Name: FLAG_ENABLE_WEB_SHELL, Value: true,
			Usage:   "allow the admin to open a shell in app containers (audited); false removes the route",
			Sources: cli.EnvVars(envName(FLAG_ENABLE_WEB_SHELL)),
		},
	}
}

func durationFlag(name string, value time.Duration, usage string) *cli.DurationFlag {
	return &cli.DurationFlag{Name: name, Value: value, Usage: usage, Sources: cli.EnvVars(envName(name))}
}

func FromCommand(cmd *cli.Command) *Config {
	return &Config{
		PathDataDir:            cmd.String(FLAG_PATH_DATA_DIR),
		HostListen:             cmd.String(FLAG_HOST_LISTEN),
		DomainAdmin:            cmd.String(FLAG_DOMAIN_ADMIN),
		URLCaddyAdmin:          cmd.String(FLAG_URL_CADDY_ADMIN),
		HostCaddyListen:        cmd.String(FLAG_HOST_CADDY_LISTEN),
		EmailACME:              cmd.String(FLAG_EMAIL_ACME),
		PathDockerSocket:       cmd.String(FLAG_PATH_DOCKER_SOCKET),
		DurationDeployTimeout:  cmd.Duration(FLAG_DURATION_DEPLOY_TIMEOUT),
		DurationHealthTimeout:  cmd.Duration(FLAG_DURATION_HEALTH_TIMEOUT),
		DurationHealthInterval: cmd.Duration(FLAG_DURATION_HEALTH_INTERVAL),
		CountImagesKept:        int(cmd.Int(FLAG_COUNT_IMAGES_KEPT)),
		EnableWebShell:         cmd.Bool(FLAG_ENABLE_WEB_SHELL),
	}
}

func (c Config) ValidateServe() error {
	if c.DomainAdmin == "" {
		return fmt.Errorf("admin domain is required (--%s or %s)", FLAG_DOMAIN_ADMIN, envName(FLAG_DOMAIN_ADMIN))
	}
	if err := validate.Domain(c.DomainAdmin); err != nil {
		return err
	}
	if !filepath.IsAbs(c.PathDockerSocket) {
		return errors.New("docker socket path must be absolute")
	}
	if c.DurationDeployTimeout < MINIMUM_DURATION_DEPLOY {
		return fmt.Errorf("deploy timeout must be at least %s", MINIMUM_DURATION_DEPLOY)
	}
	if c.DurationHealthInterval <= 0 {
		return errors.New("health interval must be positive")
	}
	if c.DurationHealthTimeout < c.DurationHealthInterval {
		return errors.New("health timeout must be at least one health interval")
	}
	if c.DurationHealthTimeout >= c.DurationDeployTimeout {
		return fmt.Errorf("health timeout (%s) must be shorter than the deploy timeout (%s)", c.DurationHealthTimeout, c.DurationDeployTimeout)
	}
	if c.CountImagesKept < MINIMUM_COUNT_IMAGES_KEPT {
		return fmt.Errorf("images kept per app must be at least %d", MINIMUM_COUNT_IMAGES_KEPT)
	}
	return nil
}
