package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/urfave/cli/v3"
)

var version = "dev"

const (
	EXIT_DEPLOYED      = 0
	EXIT_DEPLOY_FAILED = 1
	EXIT_USAGE         = 2

	DURATION_WAIT_DEFAULT = 15 * time.Minute
	SIZE_RESPONSE_MAXIMUM = 4 << 20
	PREFIX_ENV            = "DTY_"
	NAME_ENV_TOKEN        = PREFIX_ENV + "TOKEN"
	NAME_ENV_SERVER       = PREFIX_ENV + "SERVER"
	NAME_ENV_APP          = PREFIX_ENV + "APP"
	HOST_LOCALHOST        = "localhost"

	FLAG_SERVER  = "server"
	FLAG_APP     = "app"
	FLAG_IMAGE   = "image"
	FLAG_ENV     = "env"
	FLAG_NO_WAIT = "no-wait"
	FLAG_TIMEOUT = "timeout"
	FLAG_TO      = "to"
)

func newCommand(stdout, stderr io.Writer) *cli.Command {
	return &cli.Command{
		Name:            "dty",
		Usage:           "the daemontty client",
		Version:         version,
		HideHelpCommand: true,
		Writer:          stdout,
		ErrWriter:       stderr,
		// Returning errors to run() instead of letting urfave/cli call os.Exit
		// keeps the CI exit-code contract (ADR 0020) in one place.
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		Commands: []*cli.Command{
			{
				Name:  "deploy",
				Usage: "deploy an image to an app and print the deploy log",
				// Env override values may legitimately contain commas.
				DisableSliceFlagSeparator: true,
				Description:               DESCRIPTION_CONTRACT,
				Flags: append(commonFlags(),
					&cli.StringFlag{Name: FLAG_IMAGE, Usage: "image reference, e.g. registry.gitlab.com/me/app:abc123", Required: true},
					&cli.StringSliceFlag{Name: FLAG_ENV, Usage: "per-deploy env override KEY=VALUE (repeatable)"},
				),
				Action: deploy,
			},
			{
				Name:        "rollback",
				Usage:       "put an earlier deploy back: exact image and env (default: whatever was live before the current deploy)",
				Description: DESCRIPTION_CONTRACT,
				Flags: append(commonFlags(),
					&cli.Int64Flag{Name: FLAG_TO, Usage: "deploy id to roll back to (see the deploy history)"},
				),
				Action: rollback,
			},
		},
	}
}

const DESCRIPTION_CONTRACT = "The deploy token is read from " + NAME_ENV_TOKEN + " only, never from a flag.\n" +
	"Exit status: 0 live, 1 failed (previous version still serving), 2 usage or connection error."

func commonFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: FLAG_SERVER, Usage: "daemontty URL, e.g. https://deploy.example.com", Sources: cli.EnvVars(NAME_ENV_SERVER), Required: true},
		&cli.StringFlag{Name: FLAG_APP, Usage: "app name", Sources: cli.EnvVars(NAME_ENV_APP), Required: true},
		&cli.BoolFlag{Name: FLAG_NO_WAIT, Usage: "return once queued instead of waiting for the result"},
		&cli.DurationFlag{Name: FLAG_TIMEOUT, Value: DURATION_WAIT_DEFAULT, Usage: "give up waiting after this long"},
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	err := newCommand(stdout, stderr).Run(ctx, args)
	if err == nil {
		return EXIT_DEPLOYED
	}
	fmt.Fprintln(stderr, "dty:", err)
	// urfave/cli has exit codes of its own (3 for an unknown command); CI is
	// promised only 0, 1 and 2, so anything that is not a failed deploy is usage.
	var ec cli.ExitCoder
	if errors.As(err, &ec) && ec.ExitCode() == EXIT_DEPLOY_FAILED {
		return EXIT_DEPLOY_FAILED
	}
	return EXIT_USAGE
}

func main() {
	os.Exit(run(context.Background(), os.Args, os.Stdout, os.Stderr))
}

func parseEnv(pairs []string) (map[string]string, error) {
	env := map[string]string{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("--%s %q: expected KEY=VALUE", FLAG_ENV, p)
		}
		env[k] = v
	}
	return env, nil
}

type deployResult struct {
	Deploy struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
		Image  string `json:"image"`
		Log    string `json:"log"`
	} `json:"deploy"`
	StatusURL string `json:"status_url"`
	Error     string `json:"error"`
}

func usageError(format string, args ...any) error {
	return cli.Exit(fmt.Sprintf(format, args...), EXIT_USAGE)
}

func deploy(ctx context.Context, cmd *cli.Command) error {
	env, err := parseEnv(cmd.StringSlice(FLAG_ENV))
	if err != nil {
		return usageError("%v", err)
	}
	image := cmd.String(FLAG_IMAGE)
	return submit(ctx, cmd, "deploy", map[string]any{"image": image, "env": env},
		fmt.Sprintf("deploying %s to %s", image, cmd.String(FLAG_APP)))
}

func rollback(ctx context.Context, cmd *cli.Command) error {
	var body map[string]any
	what := "rolling back " + cmd.String(FLAG_APP)
	if cmd.IsSet(FLAG_TO) {
		body = map[string]any{"deploy_id": cmd.Int64(FLAG_TO)}
		what += fmt.Sprintf(" to deploy #%d", cmd.Int64(FLAG_TO))
	}
	return submit(ctx, cmd, "rollback", body, what)
}

// Both commands share the ADR 0021 contract, so one function maps the HTTP
// outcome to dty's exit codes.
func submit(ctx context.Context, cmd *cli.Command, action string, body map[string]any, what string) error {
	stdout, stderr := cmd.Root().Writer, cmd.Root().ErrWriter
	token := os.Getenv(NAME_ENV_TOKEN)
	if token == "" {
		return usageError("%s is not set", NAME_ENV_TOKEN)
	}
	base, err := checkServer(cmd.String(FLAG_SERVER))
	if err != nil {
		return usageError("%v", err)
	}
	u := base.JoinPath("api", "apps", cmd.String(FLAG_APP), action)
	if cmd.Bool(FLAG_NO_WAIT) {
		u.RawQuery = "wait=false"
	}
	var payload io.Reader = http.NoBody
	if body != nil {
		js, _ := json.Marshal(body)
		payload = bytes.NewReader(js)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), payload)
	if err != nil {
		return usageError("%v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "dty/"+version)

	fmt.Fprintf(stderr, "dty: %s ...\n", what)
	resp, err := (&http.Client{Timeout: cmd.Duration(FLAG_TIMEOUT)}).Do(req)
	if err != nil {
		return usageError("%v", err)
	}
	defer resp.Body.Close()
	var res deployResult
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, SIZE_RESPONSE_MAXIMUM))
	if err := json.Unmarshal(raw, &res); err != nil {
		return usageError("unexpected response (%s): %s", resp.Status, bytes.TrimSpace(raw))
	}
	if res.Deploy.Log != "" {
		fmt.Fprint(stdout, res.Deploy.Log)
	}
	switch resp.StatusCode {
	case http.StatusOK:
		fmt.Fprintf(stderr, "dty: deploy #%d succeeded\n", res.Deploy.ID)
		return nil
	case http.StatusAccepted:
		fmt.Fprintf(stderr, "dty: deploy #%d queued; status: %s\n", res.Deploy.ID, base.JoinPath(res.StatusURL))
		return nil
	case http.StatusUnprocessableEntity:
		return cli.Exit(fmt.Sprintf("deploy #%d failed: %s", res.Deploy.ID, res.Error), EXIT_DEPLOY_FAILED)
	default:
		return usageError("%s: %s", resp.Status, res.Error)
	}
}

// A deploy token over plain HTTP would be readable by anyone on the path.
func checkServer(s string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(s, "/"))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid server URL %q", s)
	}
	if u.Scheme == "https" {
		return u, nil
	}
	if host := u.Hostname(); u.Scheme == "http" && (host == HOST_LOCALHOST || net.ParseIP(host).IsLoopback()) {
		return u, nil
	}
	return nil, fmt.Errorf("server URL must use https (got %q)", s)
}
