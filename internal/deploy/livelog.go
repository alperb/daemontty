package deploy

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Followers that fall this far behind are disconnected rather than allowed
// to stall the deploy; they can reconnect and get a fresh snapshot.
const COUNT_LOG_SUBSCRIBER_BUFFER = 256

type logBuf struct {
	mu   sync.Mutex
	sb   strings.Builder
	subs map[chan string]struct{}
	done bool
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sb.Write(p)
	chunk := string(p)
	for ch := range l.subs {
		select {
		case ch <- chunk:
		default:
			delete(l.subs, ch)
			close(ch)
		}
	}
	return len(p), nil
}

func (l *logBuf) printf(format string, args ...any) {
	fmt.Fprintf(l, time.Now().UTC().Format(FORMAT_LOG_TIME)+" "+format+"\n", args...)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sb.String()
}

func (l *logBuf) subscribe() (string, <-chan string, func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ch := make(chan string, COUNT_LOG_SUBSCRIBER_BUFFER)
	if l.done {
		close(ch)
		return l.sb.String(), ch, func() {}
	}
	if l.subs == nil {
		l.subs = map[chan string]struct{}{}
	}
	l.subs[ch] = struct{}{}
	cancel := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if _, ok := l.subs[ch]; ok {
			delete(l.subs, ch)
			close(ch)
		}
	}
	return l.sb.String(), ch, cancel
}

func (l *logBuf) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.done = true
	for ch := range l.subs {
		close(ch)
	}
	l.subs = nil
}

func (d *Deployer) registerLive(deployID int64) *logBuf {
	log := &logBuf{}
	d.liveMu.Lock()
	defer d.liveMu.Unlock()
	if d.live == nil {
		d.live = map[int64]*logBuf{}
	}
	d.live[deployID] = log
	return log
}

// Runs after the final result is stored, so a follower whose stream ends can
// read the deploy's terminal status from the database.
func (d *Deployer) unregisterLive(deployID int64, log *logBuf) {
	d.liveMu.Lock()
	delete(d.live, deployID)
	d.liveMu.Unlock()
	log.close()
}

// While the deploy runs: its log so far plus a channel of new chunks that
// closes when it finishes. Once it is over, live is false and the stored log
// is authoritative.
func (d *Deployer) FollowLog(deployID int64) (snapshot string, chunks <-chan string, cancel func(), live bool) {
	d.liveMu.Lock()
	log, ok := d.live[deployID]
	d.liveMu.Unlock()
	if !ok {
		return "", nil, func() {}, false
	}
	snapshot, chunks, cancel = log.subscribe()
	return snapshot, chunks, cancel, true
}
