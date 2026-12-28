package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckServer(t *testing.T) {
	for _, ok := range []string{"https://deploy.example.com", "https://d.example.com/", "http://localhost:8080", "http://127.0.0.1:8080"} {
		if _, err := checkServer(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://deploy.example.com", "deploy.example.com", "ftp://x", ""} {
		if _, err := checkServer(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

type result struct {
	code   int
	stdout string
	stderr string
	body   map[string]any
	req    *http.Request
}

func runDeploy(t *testing.T, status int, resp string, extra ...string) result {
	t.Helper()
	var r result
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.req = req
		json.NewDecoder(req.Body).Decode(&r.body)
		w.WriteHeader(status)
		w.Write([]byte(resp))
	}))
	defer srv.Close()
	t.Setenv(NAME_ENV_TOKEN, "dty_secret")
	var out, errOut bytes.Buffer
	args := append([]string{"dty", "deploy", "--server", srv.URL, "--app", "web", "--image", "nginx:1"}, extra...)
	r.code = run(context.Background(), args, &out, &errOut)
	r.stdout, r.stderr = out.String(), errOut.String()
	return r
}

func TestDeploySuccess(t *testing.T) {
	r := runDeploy(t, 200, `{"deploy":{"id":7,"status":"succeeded","log":"12:00:00 pulling\n"}}`,
		"--env", "A=1", "--env", "B=x=y", "--env", "C=a,b")
	if r.code != EXIT_DEPLOYED || !strings.Contains(r.stdout, "pulling") {
		t.Fatalf("code=%d out=%q err=%q", r.code, r.stdout, r.stderr)
	}
	if r.req.URL.Path != "/api/apps/web/deploy" || r.req.Header.Get("Authorization") != "Bearer dty_secret" || r.req.URL.RawQuery != "" {
		t.Fatalf("request: %s %v", r.req.URL, r.req.Header)
	}
	env := r.body["env"].(map[string]any)
	if r.body["image"] != "nginx:1" || env["A"] != "1" || env["B"] != "x=y" || env["C"] != "a,b" {
		t.Fatalf("body: %v", r.body)
	}
}

func TestDeployExitCodes(t *testing.T) {
	if r := runDeploy(t, 422, `{"deploy":{"id":8,"status":"failed"},"error":"pull failed"}`); r.code != EXIT_DEPLOY_FAILED || !strings.Contains(r.stderr, "pull failed") {
		t.Fatalf("failed deploy: %d %q", r.code, r.stderr)
	}
	if r := runDeploy(t, 401, `{"error":"invalid deploy token for this app"}`); r.code != EXIT_USAGE {
		t.Fatalf("auth error: %d", r.code)
	}
	if r := runDeploy(t, 202, `{"deploy":{"id":9,"status":"running"},"status_url":"/api/apps/web/deploys/9"}`, "--no-wait"); r.code != EXIT_DEPLOYED || r.req.URL.RawQuery != "wait=false" {
		t.Fatalf("no-wait: %d", r.code)
	}
}

func TestUsageErrors(t *testing.T) {
	cases := map[string][]string{
		"missing image":   {"dty", "deploy", "--server", "https://x.example.com", "--app", "a"},
		"bad env":         {"dty", "deploy", "--server", "https://x.example.com", "--app", "a", "--image", "i", "--env", "NOEQUALS"},
		"http server":     {"dty", "deploy", "--server", "http://x.example.com", "--app", "a", "--image", "i"},
		"unknown command": {"dty", "nope"},
	}
	t.Setenv(NAME_ENV_TOKEN, "dty_secret")
	for name, args := range cases {
		var out, errOut bytes.Buffer
		if code := run(context.Background(), args, &out, &errOut); code != EXIT_USAGE {
			t.Errorf("%s: code=%d err=%q", name, code, errOut.String())
		}
	}
}

func runRollback(t *testing.T, status int, resp string, extra ...string) result {
	t.Helper()
	var r result
	var raw []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.req = req
		raw, _ = io.ReadAll(req.Body)
		json.Unmarshal(raw, &r.body)
		w.WriteHeader(status)
		w.Write([]byte(resp))
	}))
	defer srv.Close()
	t.Setenv(NAME_ENV_TOKEN, "dty_secret")
	var out, errOut bytes.Buffer
	args := append([]string{"dty", "rollback", "--server", srv.URL, "--app", "web"}, extra...)
	r.code = run(context.Background(), args, &out, &errOut)
	r.stdout, r.stderr = out.String(), errOut.String()
	if len(raw) == 0 {
		r.body = nil
	}
	return r
}

func TestRollback(t *testing.T) {
	r := runRollback(t, 200, `{"deploy":{"id":5,"status":"succeeded","log":"restored\n"}}`)
	if r.code != EXIT_DEPLOYED || r.req.URL.Path != "/api/apps/web/rollback" || r.body != nil || !strings.Contains(r.stdout, "restored") {
		t.Fatalf("default rollback: code=%d path=%s body=%v", r.code, r.req.URL.Path, r.body)
	}
	r = runRollback(t, 200, `{"deploy":{"id":6,"status":"succeeded"}}`, "--to", "2")
	if r.code != EXIT_DEPLOYED || r.body["deploy_id"] != float64(2) {
		t.Fatalf("--to: code=%d body=%v", r.code, r.body)
	}
	if r := runRollback(t, 422, `{"deploy":{"id":7,"status":"failed"},"error":"health check failed"}`); r.code != EXIT_DEPLOY_FAILED {
		t.Fatalf("failed rollback: %d", r.code)
	}
	if r := runRollback(t, 409, `{"error":"nothing to roll back to: no earlier deploy went live"}`); r.code != EXIT_USAGE || !strings.Contains(r.stderr, "nothing to roll back to") {
		t.Fatalf("no target: %d %q", r.code, r.stderr)
	}
}

func TestDeployRequiresToken(t *testing.T) {
	t.Setenv(NAME_ENV_TOKEN, "")
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"dty", "deploy", "--server", "https://x.example.com", "--app", "a", "--image", "i"}, &out, &errOut)
	if code != EXIT_USAGE || !strings.Contains(errOut.String(), NAME_ENV_TOKEN) {
		t.Fatalf("%d %q", code, errOut.String())
	}
}

func TestEnvVarsSatisfyRequiredFlags(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		gotPath = req.URL.Path
		w.Write([]byte(`{"deploy":{"id":1,"status":"succeeded"}}`))
	}))
	defer srv.Close()
	t.Setenv(NAME_ENV_TOKEN, "dty_secret")
	t.Setenv(NAME_ENV_SERVER, srv.URL)
	t.Setenv(NAME_ENV_APP, "from-env")
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"dty", "deploy", "--image", "nginx:1"}, &out, &errOut); code != EXIT_DEPLOYED || gotPath != "/api/apps/from-env/deploy" {
		t.Fatalf("code=%d path=%q err=%q", code, gotPath, errOut.String())
	}
}
