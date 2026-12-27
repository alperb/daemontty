package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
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
)

const usage = `dty: the DaemonTTY client

Usage:
  dty deploy --image IMAGE [--app NAME] [--server URL] [--env KEY=VALUE]... [--no-wait]
  dty version

Environment:
  DTY_TOKEN    deploy token for the app (required; never pass it as a flag)
  DTY_SERVER   e.g. https://deploy.example.com (or --server)
  DTY_APP      app name (or --app)

Exit status: 0 deployed, 1 deploy failed (previous version still serving), 2 usage or connection error.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(EXIT_USAGE)
	}
	switch os.Args[1] {
	case "deploy":
		os.Exit(deploy(os.Args[2:], os.Stdout, os.Stderr))
	case "version", "--version":
		fmt.Println(version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(EXIT_USAGE)
	}
}

type envFlag map[string]string

func (e envFlag) String() string { return "" }

func (e envFlag) Set(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok || k == "" {
		return errors.New("expected KEY=VALUE")
	}
	e[k] = v
	return nil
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

func deploy(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("deploy", flag.ContinueOnError)
	fs.SetOutput(stderr)
	server := fs.String("server", os.Getenv(NAME_ENV_SERVER), "DaemonTTY URL ["+NAME_ENV_SERVER+"]")
	app := fs.String("app", os.Getenv(NAME_ENV_APP), "app name ["+NAME_ENV_APP+"]")
	image := fs.String("image", "", "image reference to deploy, e.g. registry.gitlab.com/me/app:abc123")
	noWait := fs.Bool("no-wait", false, "return once the deploy is queued instead of waiting for the result")
	timeout := fs.Duration("timeout", DURATION_WAIT_DEFAULT, "give up waiting after this long")
	env := envFlag{}
	fs.Var(env, "env", "per-deploy env override KEY=VALUE (repeatable)")
	if err := fs.Parse(args); err != nil {
		return EXIT_USAGE
	}
	token := os.Getenv(NAME_ENV_TOKEN)
	switch {
	case token == "":
		fmt.Fprintln(stderr, "dty: "+NAME_ENV_TOKEN+" is not set")
		return EXIT_USAGE
	case *server == "" || *app == "" || *image == "":
		fmt.Fprintln(stderr, "dty: --server, --app and --image are required")
		return EXIT_USAGE
	}
	base, err := checkServer(*server)
	if err != nil {
		fmt.Fprintln(stderr, "dty:", err)
		return EXIT_USAGE
	}

	body, _ := json.Marshal(map[string]any{"image": *image, "env": env})
	u := base.JoinPath("api", "apps", *app, "deploy")
	if *noWait {
		u.RawQuery = "wait=false"
	}
	req, _ := http.NewRequest(http.MethodPost, u.String(), bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "dty/"+version)

	fmt.Fprintf(stderr, "dty: deploying %s to %s ...\n", *image, *app)
	resp, err := (&http.Client{Timeout: *timeout}).Do(req)
	if err != nil {
		fmt.Fprintln(stderr, "dty:", err)
		return EXIT_USAGE
	}
	defer resp.Body.Close()
	var res deployResult
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, SIZE_RESPONSE_MAXIMUM))
	if err := json.Unmarshal(raw, &res); err != nil {
		fmt.Fprintf(stderr, "dty: unexpected response (%s): %s\n", resp.Status, bytes.TrimSpace(raw))
		return EXIT_USAGE
	}
	if res.Deploy.Log != "" {
		fmt.Fprint(stdout, res.Deploy.Log)
	}
	switch resp.StatusCode {
	case http.StatusOK:
		fmt.Fprintf(stderr, "dty: deploy #%d succeeded\n", res.Deploy.ID)
		return EXIT_DEPLOYED
	case http.StatusAccepted:
		fmt.Fprintf(stderr, "dty: deploy #%d queued; status: %s\n", res.Deploy.ID, base.JoinPath(res.StatusURL))
		return EXIT_DEPLOYED
	case http.StatusUnprocessableEntity:
		fmt.Fprintf(stderr, "dty: deploy #%d failed: %s\n", res.Deploy.ID, res.Error)
		return EXIT_DEPLOY_FAILED
	default:
		fmt.Fprintf(stderr, "dty: %s: %s\n", resp.Status, res.Error)
		return EXIT_USAGE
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
