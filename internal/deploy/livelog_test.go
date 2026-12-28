package deploy

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alperb/daemontty/internal/store"
)

func TestFollowLogDuringAndAfterDeploy(t *testing.T) {
	e := setup(t)
	e.rt.pullDelay = 100 * time.Millisecond
	dep, done, err := e.d.Start(context.Background(), e.app, Request{Image: "img:1", Trigger: "api"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, chunks, cancel, live := e.d.FollowLog(dep.ID)
	defer cancel()
	if !live {
		t.Fatal("deploy should be live right after Start returns")
	}
	var b strings.Builder
	b.WriteString(snapshot)
	for c := range chunks {
		b.WriteString(c)
	}
	final := <-done
	if final.Status != store.StatusSucceeded {
		t.Fatalf("%+v", final)
	}
	if got := b.String(); got != final.Log {
		t.Fatalf("followed log differs from stored log:\nfollowed:\n%s\nstored:\n%s", got, final.Log)
	}
	if _, _, _, live := e.d.FollowLog(dep.ID); live {
		t.Fatal("finished deploy still reported live")
	}
}

func TestSlowFollowerIsDroppedNotBlocking(t *testing.T) {
	var l logBuf
	_, chunks, cancel := l.subscribe()
	defer cancel()
	for range COUNT_LOG_SUBSCRIBER_BUFFER + 1 {
		l.printf("line")
	}
	n := 0
	for range chunks {
		n++
	}
	if n != COUNT_LOG_SUBSCRIBER_BUFFER {
		t.Fatalf("got %d chunks before the slow follower was dropped", n)
	}
	if !strings.Contains(l.String(), "line") {
		t.Fatal("log lost while a follower was slow")
	}
}
