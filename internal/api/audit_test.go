package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func auditEvents(t *testing.T, h *harness, query string) []map[string]any {
	t.Helper()
	code, out := h.do("GET", "/api/audit"+query, nil)
	if code != 200 {
		t.Fatalf("audit list: %d %v", code, out)
	}
	raw, _ := out["events"].([]any)
	events := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		events = append(events, r.(map[string]any))
	}
	return events
}

func actions(events []map[string]any) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, fmt.Sprint(e["action"]))
	}
	return out
}

func TestAuditTrailCoversActionsAndHidesSecrets(t *testing.T) {
	h := newHarness(t)
	const envSecret, registrySecret = "postgres://u:env-hunter2@db", "registry-hunter2"

	h.do("POST", "/api/login", map[string]string{"password": "not the password"})
	h.login()
	h.mkApp("a")
	h.mkApp("b")
	h.do("PUT", "/api/apps/a/env", map[string]any{"env": map[string]string{"DB_URL": envSecret, "PLAIN": "1"}})
	h.do("PUT", "/api/apps/a/env", map[string]any{"env": map[string]string{"DB_URL": envSecret + "x", "NEW": "y"}})
	h.do("PUT", "/api/apps/a/registry", map[string]string{"username": "gitlab+deploy-token-1", "password": registrySecret})
	tok := h.mkToken("a")
	h.asCI(func() {
		h.do("POST", "/api/apps/a/deploy", deployBody("nginx:1"), bearer(tok))
		h.do("POST", "/api/apps/b/deploy", deployBody("nginx:1"), bearer(tok))
	})
	h.do("PATCH", "/api/apps/a", map[string]any{"port": 9090})
	h.do("DELETE", "/api/apps/b", nil)

	events := auditEvents(t, h, "")
	got := strings.Join(actions(events), ",")
	want := []string{
		ACTION_APP_DELETE, ACTION_APP_UPDATE, ACTION_TOKEN_REJECTED, ACTION_DEPLOY_START, ACTION_TOKEN_CREATE,
		ACTION_REGISTRY_SET, ACTION_ENV_REPLACE, ACTION_ENV_REPLACE, ACTION_APP_CREATE, ACTION_APP_CREATE,
		ACTION_LOGIN, ACTION_LOGIN,
	}
	if got != strings.Join(want, ",") {
		t.Fatalf("actions (newest first):\n got  %s\n want %s", got, strings.Join(want, ","))
	}

	js, _ := json.Marshal(events)
	for _, secret := range []string{envSecret, registrySecret, tok} {
		if strings.Contains(string(js), secret) {
			t.Fatalf("audit log leaks a secret: %q", secret)
		}
	}

	byAction := map[string]map[string]any{}
	for _, e := range events {
		if _, seen := byAction[e["action"].(string)]; !seen {
			byAction[e["action"].(string)] = e
		}
	}
	if e := byAction[ACTION_DEPLOY_START]; e["actor_kind"] != ACTOR_TOKEN || e["actor_label"] != "ci" || e["app"] != "a" {
		t.Fatalf("deploy event actor: %v", e)
	}
	if e := byAction[ACTION_TOKEN_REJECTED]; e["actor_kind"] != ACTOR_TOKEN || e["outcome"] != OUTCOME_DENIED || e["app"] != "b" {
		t.Fatalf("rejected token event: %v", e)
	}
	if e := byAction[ACTION_APP_DELETE]; e["app"] != "b" || e["actor_kind"] != ACTOR_ADMIN {
		t.Fatalf("app name must survive the app's deletion: %v", e)
	}
	env := byAction[ACTION_ENV_REPLACE]["detail"].(map[string]any)
	if fmt.Sprint(env["added"]) != "[NEW]" || fmt.Sprint(env["removed"]) != "[PLAIN]" || fmt.Sprint(env["changed"]) != "[DB_URL]" {
		t.Fatalf("env diff: %v", env)
	}
	port := byAction[ACTION_APP_UPDATE]["detail"].(map[string]any)["port"].(map[string]any)
	if port["from"] != float64(8080) || port["to"] != float64(9090) {
		t.Fatalf("update diff: %v", port)
	}
	last := events[len(events)-1]
	if last["action"] != ACTION_LOGIN || last["outcome"] != OUTCOME_FAILED || last["actor_kind"] != ACTOR_ANONYMOUS {
		t.Fatalf("failed login event: %v", last)
	}
}

func TestAuditFiltersAndPaging(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	h.mkApp("b")
	h.mkToken("a")

	if got := actions(auditEvents(t, h, "?app=b")); strings.Join(got, ",") != ACTION_APP_CREATE {
		t.Fatalf("app filter: %v", got)
	}
	if got := actions(auditEvents(t, h, "?action="+ACTION_APP_CREATE)); len(got) != 2 {
		t.Fatalf("action filter: %v", got)
	}
	if got := auditEvents(t, h, "?actor="+ACTOR_TOKEN); len(got) != 0 {
		t.Fatalf("actor filter: %v", got)
	}
	code, page := h.do("GET", "/api/audit?limit=2", nil)
	first := page["events"].([]any)
	if code != 200 || len(first) != 2 {
		t.Fatalf("page 1: %d %v", code, page)
	}
	rest := auditEvents(t, h, fmt.Sprintf("?before=%v", page["next_before"]))
	if len(rest) != 2 || rest[0]["id"].(float64) >= first[1].(map[string]any)["id"].(float64) {
		t.Fatalf("page 2: %v", rest)
	}
}

func TestAuditIsAdminOnly(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	tok := h.mkToken("a")
	h.asCI(func() {
		if code, _ := h.do("GET", "/api/audit", nil, bearer(tok)); code != 401 {
			t.Fatalf("deploy token read the audit log: %d", code)
		}
	})
}
