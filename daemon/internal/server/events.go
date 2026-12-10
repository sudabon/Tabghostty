// Tabghostty: the event stream behind GET /api/events (openspec/changes/add-automation-cli
// design D7, spec automation-cli「Event stream API」). Not part of upstream webtabinal; see
// daemon/UPSTREAM.md for the matching changes in ws.go (publishing a copy of each broadcast) and
// server.go (the route and ending every stream on shutdown).
//
// The bus keeps its subscribers apart from the WebSocket clients: each subscriber has its own
// bounded queue, and one that falls behind is ended without delaying anyone else.

package server

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/sudabon/webtabinal/internal/session"
)

const (
	// eventQueueSize is how many undelivered events one subscriber may hold.
	eventQueueSize = 256
	// eventWriteTimeout bounds one write to a subscriber.
	eventWriteTimeout = 10 * time.Second
	// eventTimeLayout is RFC 3339 with milliseconds; times are written in UTC.
	eventTimeLayout = "2006-01-02T15:04:05.000Z07:00"

	eventEndOverflow = "overflow"
	eventEndDisabled = "disabled"
	eventEndShutdown = "shutdown"
)

var (
	errEventsClosed     = errors.New("event stream is shutting down")
	errEventsNoSession  = errors.New("session not found")
	errEventsNotAllowed = errors.New("automation is disabled")
)

// eventBus numbers the daemon's events and hands a copy of each to every subscriber.
type eventBus struct {
	now func() time.Time

	mu     sync.Mutex
	seq    int64
	subs   map[*eventSubscriber]struct{}
	known  map[string]struct{} // session IDs of the last published list (session_created/closed)
	closed bool
}

// eventSubscriber is one GET /api/events stream. Its queue holds encoded lines, each ending in a
// line feed; one line is shared by every subscriber and must not be changed. When the bus ends
// it, reason is set and done is closed; the stream's handler then writes the end line.
type eventSubscriber struct {
	sid    string
	queue  chan []byte
	done   chan struct{}
	reason string
}

func newEventBus(initial []session.Info) *eventBus {
	b := &eventBus{
		now:   time.Now,
		subs:  map[*eventSubscriber]struct{}{},
		known: map[string]struct{}{},
	}
	for _, info := range initial {
		b.known[info.ID] = struct{}{}
	}
	return b
}

func (b *eventBus) stamp() string {
	return b.now().UTC().Format(eventTimeLayout)
}

// publish numbers payload and queues a copy of it, with seq and at, for every subscriber whose
// filter it passes. payload itself is not changed (it is also the WebSocket frame). A subscriber
// whose queue is full is ended with overflow; publish never waits for a subscriber.
func (b *eventBus) publish(payload map[string]any) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.publishLocked(payload)
}

func (b *eventBus) publishLocked(payload map[string]any) {
	sid, _ := payload["sid"].(string)
	b.seq++
	event := maps.Clone(payload)
	event["seq"] = b.seq
	event["at"] = b.stamp()
	line, err := encodeEventLine(event)
	if err != nil {
		b.seq--
		return
	}
	for sub := range b.subs {
		if sub.sid != "" && sub.sid != sid {
			continue
		}
		select {
		case sub.queue <- line:
		default:
			b.endLocked(sub, eventEndOverflow)
		}
	}
}

// publishSessions compares the session list with the last one and publishes session_created for
// each new session (in list order) and session_closed for each one that left. The list is read
// under the bus lock, so concurrent callers publish the differences in the order they read them.
func (b *eventBus) publishSessions(list func() []session.Info) {
	if b == nil || list == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	current := list()
	next := make(map[string]struct{}, len(current))
	for _, info := range current {
		next[info.ID] = struct{}{}
		if _, ok := b.known[info.ID]; !ok {
			b.publishLocked(map[string]any{"t": "session_created", "sid": info.ID, "session": info})
		}
	}
	for id := range b.known {
		if _, ok := next[id]; !ok {
			b.publishLocked(map[string]any{"t": "session_closed", "sid": id})
		}
	}
	b.known = next
}

// subscribe registers a subscriber and returns it with its first line: the current sessions (only
// sid when it is not empty), carrying the seq of the last event published before it. Both happen
// under the bus lock, so the subscriber gets every later event once and no earlier one. allowed,
// when not nil, is checked under the same lock, so a stream cannot start after closeAll(disabled).
func (b *eventBus) subscribe(sid string, list func() []session.Info, allowed func() bool) (*eventSubscriber, []byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, nil, errEventsClosed
	}
	if allowed != nil && !allowed() {
		return nil, nil, errEventsNotAllowed
	}
	sessions := []session.Info{}
	if list != nil {
		sessions = list()
	}
	if sid != "" {
		var only []session.Info
		for _, info := range sessions {
			if info.ID == sid {
				only = append(only, info)
				break
			}
		}
		if len(only) == 0 {
			return nil, nil, errEventsNoSession
		}
		sessions = only
	}
	first, err := encodeEventLine(map[string]any{"t": "sessions", "list": sessions, "seq": b.seq, "at": b.stamp()})
	if err != nil {
		return nil, nil, err
	}
	sub := &eventSubscriber{sid: sid, queue: make(chan []byte, eventQueueSize), done: make(chan struct{})}
	b.subs[sub] = struct{}{}
	return sub, first, nil
}

// unsubscribe removes a subscriber whose stream ended on its own (the client left).
func (b *eventBus) unsubscribe(sub *eventSubscriber) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.subs, sub)
}

// end ends one subscriber with reason.
func (b *eventBus) end(sub *eventSubscriber, reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.endLocked(sub, reason)
}

func (b *eventBus) endLocked(sub *eventSubscriber, reason string) {
	if _, ok := b.subs[sub]; !ok {
		return
	}
	delete(b.subs, sub)
	sub.reason = reason
	close(sub.done)
}

// closeAll ends every current subscriber with reason; later subscriptions are still accepted.
func (b *eventBus) closeAll(reason string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for sub := range b.subs {
		b.endLocked(sub, reason)
	}
}

// shutdown ends every subscriber and refuses new ones, so http.Server.Shutdown is not left
// waiting on an open stream.
func (b *eventBus) shutdown() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for sub := range b.subs {
		b.endLocked(sub, eventEndShutdown)
	}
}

// encodeEventLine encodes one line of the stream, line feed included.
func encodeEventLine(v map[string]any) ([]byte, error) {
	line, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(line, '\n'), nil
}

// subscribers reports how many streams are open (tests).
func (b *eventBus) subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

// handleEvents serves GET /api/events: one JSON object per line, starting with the current
// sessions, until the client leaves or the bus ends the stream.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !s.automationAllowed(w) {
		return
	}
	if s.hub == nil || s.hub.events == nil {
		http.Error(w, "events unavailable", http.StatusServiceUnavailable)
		return
	}
	sid := r.URL.Query().Get("session")
	sub, first, err := s.hub.events.subscribe(sid, s.hub.manager.List, s.automationEnabled)
	switch {
	case errors.Is(err, errEventsNoSession):
		http.Error(w, "session not found", http.StatusNotFound)
		return
	case errors.Is(err, errEventsNotAllowed):
		writeAutomationDisabled(w)
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer s.hub.events.unsubscribe(sub)

	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	write := func(line []byte) bool {
		// A ResponseWriter without deadlines (a test recorder) is used as is.
		_ = rc.SetWriteDeadline(time.Now().Add(eventWriteTimeout))
		if _, err := w.Write(line); err != nil {
			return false
		}
		if err := rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return false
		}
		return true
	}
	if !write(first) {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.done:
			if end, err := encodeEventLine(map[string]any{"t": "end", "reason": sub.reason}); err == nil {
				write(end)
			}
			return
		case line := <-sub.queue:
			if !write(line) {
				// The write did not complete in time or the client left; stop
				// queueing for it so nobody else waits on it.
				s.hub.events.end(sub, eventEndOverflow)
				return
			}
		}
	}
}
