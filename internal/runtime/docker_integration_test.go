//go:build integration

// Run against a local Docker engine:
//
//	DTY_PATH_DOCKER_SOCKET=/path/to/docker.sock go test -tags integration ./internal/runtime
package runtime

import (
	"context"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDockerLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	pathSocket := os.Getenv("DTY_PATH_DOCKER_SOCKET")
	if pathSocket == "" {
		pathSocket = "/var/run/docker.sock"
	}
	d, err := NewDocker(pathSocket)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Ping(ctx); err != nil {
		t.Skipf("docker not available: %v", err)
	}
	const image = "docker.io/traefik/whoami:v1.10"
	if err := d.Pull(ctx, image, nil, os.Stderr); err != nil {
		t.Fatal(err)
	}
	imageID, err := d.ImageID(ctx, image)
	if err != nil || !strings.HasPrefix(imageID, "sha256:") {
		t.Fatalf("image ID: %q %v", imageID, err)
	}
	if again, err := d.ImageID(ctx, imageID); err != nil || again != imageID {
		t.Fatalf("lookup by ID: %q %v", again, err)
	}
	if _, err := d.ImageID(ctx, "docker.io/library/this-image-does-not-exist-dty:nope"); err != ErrImageNotFound {
		t.Fatalf("missing image: %v", err)
	}
	name := "dty-itest-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	id, err := d.Run(ctx, RunSpec{Name: name, Image: imageID, Port: 80, Env: []string{"WHOAMI_NAME=itest"},
		Labels: map[string]string{LabelManaged: "true", LabelApp: "itest"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Remove(context.Background(), id) })

	var c Container
	for range 50 {
		if c, err = d.Inspect(ctx, id); err == nil && c.Running && c.HostPort != 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !c.Running || c.HostPort == 0 || c.Labels[LabelApp] != "itest" {
		t.Fatalf("container = %+v, %v", c, err)
	}
	// The app needs a moment to bind; on Docker Desktop/colima the VM port
	// forward also lags. On a Linux host loopback is direct.
	var resp *http.Response
	for range 50 {
		if resp, err = http.Get("http://127.0.0.1:" + strconv.Itoa(c.HostPort) + "/"); err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(body) == 0 {
		t.Fatalf("GET: %d %s", resp.StatusCode, body)
	}
	lines, err := d.Logs(ctx, id, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	var logged []LogLine
	for l := range lines {
		logged = append(logged, l)
	}
	if len(logged) == 0 || logged[0].Stream == "" {
		t.Fatalf("logs: %+v", logged)
	}
	if err := d.Restart(ctx, id); err != nil {
		t.Fatal(err)
	}
	managed, err := d.ListManaged(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range managed {
		found = found || (m.ID == id && m.Image == imageID && m.Labels[LabelApp] == "itest")
	}
	if !found {
		t.Fatalf("ListManaged missed the test container: %+v", managed)
	}
	if err := d.RemoveImage(ctx, imageID); err != ErrImageInUse {
		t.Fatalf("removing an image in use: %v", err)
	}
	if err := d.Remove(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := d.RemoveImage(ctx, imageID); err != nil {
		t.Fatalf("remove unused image: %v", err)
	}
	if _, err := d.ImageID(ctx, imageID); err != ErrImageNotFound {
		t.Fatalf("image still present: %v", err)
	}
	if err := d.RemoveImage(ctx, imageID); err != nil {
		t.Fatalf("removing a missing image should be a no-op: %v", err)
	}
	if _, err := d.Inspect(ctx, id); err != ErrNotFound {
		t.Fatalf("after remove: %v", err)
	}
	if err := d.Remove(ctx, id); err != nil {
		t.Fatalf("removing a missing container should be a no-op: %v", err)
	}
	if err := d.Pull(ctx, "docker.io/library/this-image-does-not-exist-dty:nope", nil, io.Discard); err == nil {
		t.Fatal("pull of missing image succeeded")
	}
}

func TestDockerExec(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	pathSocket := os.Getenv("DTY_PATH_DOCKER_SOCKET")
	if pathSocket == "" {
		pathSocket = "/var/run/docker.sock"
	}
	d, err := NewDocker(pathSocket)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Ping(ctx); err != nil {
		t.Skipf("docker not available: %v", err)
	}
	const image = "docker.io/library/nginx:1.27-alpine"
	if err := d.Pull(ctx, image, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	id, err := d.Run(ctx, RunSpec{Name: "dty-itest-exec-" + strconv.FormatInt(time.Now().UnixNano(), 36), Image: image, Port: 80,
		Labels: map[string]string{LabelManaged: "true", LabelApp: "itest-exec"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Remove(context.Background(), id) })

	sess, err := d.Exec(ctx, id, []string{"sh", "-c", "read x; echo got-$x-$(stty size); exit 3"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if err := sess.Resize(ctx, 120, 40); err != nil {
		t.Fatalf("resize: %v", err)
	}
	if _, err := sess.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(sess)
	if !strings.Contains(string(out), "got-hello-40 120") {
		t.Fatalf("exec output: %q", out)
	}
	var code int
	for range 20 {
		if code, err = sess.ExitCode(ctx); err == nil && code != 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if code != 3 {
		t.Fatalf("exit code = %d, %v", code, err)
	}
}
