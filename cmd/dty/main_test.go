package main

import (
	"bytes"
	"encoding/json"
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

func runDeploy(t *testing.T, status int, resp string, extra ...string) (int, string, string, map[string]any, *http.Request) {
	t.Helper()
	var gotBody map[string]any
	var gotReq *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReq = r
		json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(status)
		w.Write([]byte(resp))
	}))
	defer srv.Close()
	t.Setenv("DTY_TOKEN", "dty_secret")
	var out, errOut bytes.Buffer
	args := append([]string{"--server", srv.URL, "--app", "web", "--image", "nginx:1"}, extra...)
	code := deploy(args, &out, &errOut)
	return code, out.String(), errOut.String(), gotBody, gotReq
}

func TestDeploySuccess(t *testing.T) {
	code, out, _, body, req := runDeploy(t, 200, `{"deploy":{"id":7,"status":"succeeded","log":"12:00:00 pulling\n"}}`, "--env", "A=1", "--env", "B=x=y")
	if code != EXIT_DEPLOYED || !strings.Contains(out, "pulling") {
		t.Fatalf("code=%d out=%q", code, out)
	}
	if req.URL.Path != "/api/apps/web/deploy" || req.Header.Get("Authorization") != "Bearer dty_secret" || req.URL.RawQuery != "" {
		t.Fatalf("request: %s %v", req.URL, req.Header)
	}
	env := body["env"].(map[string]any)
	if body["image"] != "nginx:1" || env["A"] != "1" || env["B"] != "x=y" {
		t.Fatalf("body: %v", body)
	}
}

func TestDeployExitCodes(t *testing.T) {
	if code, _, errOut, _, _ := runDeploy(t, 422, `{"deploy":{"id":8,"status":"failed"},"error":"pull failed"}`); code != EXIT_DEPLOY_FAILED || !strings.Contains(errOut, "pull failed") {
		t.Fatalf("failed deploy: %d %q", code, errOut)
	}
	if code, _, _, _, _ := runDeploy(t, 401, `{"error":"invalid deploy token for this app"}`); code != EXIT_USAGE {
		t.Fatalf("auth error: %d", code)
	}
	if code, _, _, _, req := runDeploy(t, 202, `{"deploy":{"id":9,"status":"running"},"status_url":"/api/apps/web/deploys/9"}`, "--no-wait"); code != EXIT_DEPLOYED || req.URL.RawQuery != "wait=false" {
		t.Fatalf("no-wait: %d", code)
	}
}

func TestDeployRequiresToken(t *testing.T) {
	t.Setenv("DTY_TOKEN", "")
	var out, errOut bytes.Buffer
	if code := deploy([]string{"--server", "https://x.example.com", "--app", "a", "--image", "i"}, &out, &errOut); code != EXIT_USAGE || !strings.Contains(errOut.String(), "DTY_TOKEN") {
		t.Fatalf("%d %q", code, errOut.String())
	}
}
