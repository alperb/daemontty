package config

import (
	"context"
	"testing"
	"time"

	"github.com/urfave/cli/v3"
)

func parse(t *testing.T, args ...string) *Config {
	t.Helper()
	var got *Config
	cmd := &cli.Command{Name: "serve", Flags: ServeFlags(), Action: func(_ context.Context, c *cli.Command) error {
		got = FromCommand(c)
		return nil
	}}
	if err := cmd.Run(context.Background(), append([]string{"serve"}, args...)); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestEnvNameMatchesFlag(t *testing.T) {
	if got := envName(FLAG_DURATION_DEPLOY_TIMEOUT); got != "DTY_DURATION_DEPLOY_TIMEOUT" {
		t.Fatalf("envName = %q", got)
	}
}

func TestDefaultsEnvAndFlagPrecedence(t *testing.T) {
	c := parse(t)
	if c.PathDataDir != DEFAULT_PATH_DATA_DIR || c.HostListen != DEFAULT_HOST_LISTEN || c.DurationDeployTimeout != DEFAULT_DURATION_DEPLOY {
		t.Fatalf("defaults: %+v", c)
	}
	t.Setenv("DTY_DOMAIN_ADMIN", "env.example.com")
	t.Setenv("DTY_DURATION_DEPLOY_TIMEOUT", "3m")
	c = parse(t)
	if c.DomainAdmin != "env.example.com" || c.DurationDeployTimeout != 3*time.Minute {
		t.Fatalf("env: %+v", c)
	}
	c = parse(t, "--domain-admin", "flag.example.com")
	if c.DomainAdmin != "flag.example.com" {
		t.Fatalf("flag must win over env: %+v", c)
	}
}

func TestWebShellSwitch(t *testing.T) {
	if !parse(t).EnableWebShell {
		t.Fatal("web shell must be on by default (ADR 0025)")
	}
	t.Setenv("DTY_ENABLE_WEB_SHELL", "false")
	if parse(t).EnableWebShell {
		t.Fatal("DTY_ENABLE_WEB_SHELL=false did not turn the shell off")
	}
}

func TestMalformedEnvDurationIsAnError(t *testing.T) {
	t.Setenv("DTY_DURATION_DEPLOY_TIMEOUT", "ten minutes")
	cmd := &cli.Command{Name: "serve", Flags: ServeFlags(), Action: func(context.Context, *cli.Command) error { return nil }}
	if err := cmd.Run(context.Background(), []string{"serve"}); err == nil {
		t.Fatal("malformed duration accepted")
	}
}

func TestValidateServe(t *testing.T) {
	valid := func() Config {
		return Config{
			DomainAdmin: "deploy.example.com", PathDockerSocket: DEFAULT_PATH_DOCKER_SOCKET,
			DurationDeployTimeout: DEFAULT_DURATION_DEPLOY, DurationHealthTimeout: DEFAULT_DURATION_HEALTH_TIMEOUT,
			DurationHealthInterval: DEFAULT_DURATION_HEALTH_INTERVAL, CountImagesKept: DEFAULT_COUNT_IMAGES_KEPT,
		}
	}
	if err := valid().ValidateServe(); err != nil {
		t.Fatal(err)
	}
	breakers := map[string]func(*Config){
		"no domain":                 func(c *Config) { c.DomainAdmin = "" },
		"relative socket":           func(c *Config) { c.PathDockerSocket = "docker.sock" },
		"short deploy timeout":      func(c *Config) { c.DurationDeployTimeout = time.Second },
		"zero health interval":      func(c *Config) { c.DurationHealthInterval = 0 },
		"health timeout < interval": func(c *Config) { c.DurationHealthTimeout = c.DurationHealthInterval / 2 },
		"health timeout >= deploy":  func(c *Config) { c.DurationHealthTimeout = c.DurationDeployTimeout },
		"no images kept":            func(c *Config) { c.CountImagesKept = 0 },
	}
	for name, breakIt := range breakers {
		c := valid()
		breakIt(&c)
		if c.ValidateServe() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
