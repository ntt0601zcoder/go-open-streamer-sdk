package openstreamer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"
)

// feed is a server whose connections are scripted, one func per connection. A connection past the last one
// is refused with a 401.
type feed struct {
	mu      sync.Mutex
	lastIDs []string
	types   string
	script  []func(w http.ResponseWriter, r *http.Request)
}

func (f *feed) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	n := len(f.lastIDs)
	f.lastIDs = append(f.lastIDs, r.URL.Query().Get("last_id"))
	f.types = r.URL.Query().Get("types")
	f.mu.Unlock()
	if n >= len(f.script) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"code":"unauthorized","message":"sign in again"}}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	f.script[n](w, r)
}

func frame(id string) string {
	return "id: " + id + "\nevent: stream.failed\ndata: {\"version\":1,\"id\":\"" + id +
		"\",\"type\":\"stream.failed\",\"stream\":\"cam1\",\"data\":{\"error\":\"x\",\"restarts\":2,\"retry_in_ms\":5}}\n\n"
}

func send(text string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, text) }
}

func feedClient(t *testing.T, f *feed) *Client {
	t.Helper()
	c := newTestClient(t, f.ServeHTTP, WithRetries(0))
	ev, ok := c.Events.(*eventsService)
	if !ok {
		t.Fatal("no eventsService")
	}
	ev.reconnectMin, ev.reconnectMax, ev.idle, ev.answer = time.Millisecond, 4*time.Millisecond, 200*time.Millisecond, 200*time.Millisecond
	return c
}

func TestSubscribeResumes(t *testing.T) {
	f := &feed{script: []func(http.ResponseWriter, *http.Request){
		send(": keep-alive\n\n" + frame("a-1") + frame("a-2") + "id: a-3\nevent: stream.failed\ndata: {"), // cut in a frame
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
		send("event: reset\ndata: {}\n\n" + frame("b-1")),
	}}
	c := feedClient(t, f)
	var got []string
	var last error
	drops := 0
	opts := SubscribeOptions{Types: []string{"stream.*", "input.*"}, OnDisconnect: func(error) { drops++ }}
	for ev, err := range c.Events.SubscribeWith(context.Background(), opts) {
		if err != nil {
			last = err
			continue // the loop must end by itself
		}
		if ev.Type == EventReset {
			got = append(got, "reset")
			continue
		}
		var d StreamFailedData
		if err := ev.DecodeData(&d); err != nil || ev.Type != EventStreamFailed || ev.Stream != "cam1" || d.RetryInMS != 5 {
			t.Errorf("%+v, %+v, %v", ev, d, err)
		}
		got = append(got, ev.ID)
	}
	if want := []string{"a-1", "a-2", "reset", "b-1"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if want := []string{"", "a-2", "a-2", "b-1"}; !slices.Equal(f.lastIDs, want) {
		t.Errorf("resumed after %q, want %q", f.lastIDs, want)
	}
	if !HasCode(last, CodeUnauthorized) || drops != 3 || f.types != "stream.*,input.*" {
		t.Errorf("ended with %v after %d drops, types %q", last, drops, f.types)
	}
}

func TestSubscribeResetsWithoutAResumePoint(t *testing.T) {
	c := feedClient(t, &feed{script: []func(http.ResponseWriter, *http.Request){send(""), send(frame("a-9"))}})
	var got []EventType
	for ev, err := range c.Events.Subscribe(context.Background()) {
		if err == nil {
			got = append(got, ev.Type)
		}
	}
	if want := []EventType{EventReset, EventStreamFailed}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSubscribeEnds(t *testing.T) {
	silent := func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, frame("a-1"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}

	t.Run("break", func(t *testing.T) {
		f := &feed{script: []func(http.ResponseWriter, *http.Request){silent}}
		for _, err := range feedClient(t, f).Events.Subscribe(context.Background()) {
			if err != nil {
				t.Error(err)
			}
			break
		}
		if len(f.lastIDs) != 1 {
			t.Errorf("%d connections", len(f.lastIDs))
		}
	})
	t.Run("context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var last error
		for _, err := range feedClient(t, &feed{script: []func(http.ResponseWriter, *http.Request){silent}}).Events.Subscribe(ctx) {
			last = err
			cancel()
		}
		if !errors.Is(last, context.Canceled) {
			t.Errorf("ended with %v", last)
		}
	})
	t.Run("first connection", func(t *testing.T) {
		f := &feed{script: []func(http.ResponseWriter, *http.Request){
			func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) },
		}}
		n := 0
		for _, err := range feedClient(t, f).Events.Subscribe(context.Background()) {
			if n++; err == nil {
				t.Error("no error")
			}
		}
		if n != 1 || len(f.lastIDs) != 1 {
			t.Errorf("%d yields, %d connections", n, len(f.lastIDs))
		}
	})
	t.Run("dead connection", func(t *testing.T) {
		f := &feed{script: []func(http.ResponseWriter, *http.Request){silent, send(frame("a-2"))}}
		n := 0
		for _, err := range feedClient(t, f).Events.Subscribe(context.Background()) {
			if err == nil {
				n++
				time.Sleep(250 * time.Millisecond) // slow work is not silence
			}
		}
		if n != 2 {
			t.Errorf("%d events", n)
		}
	})
	t.Run("panic", func(t *testing.T) {
		closed := make(chan struct{})
		f := &feed{script: []func(http.ResponseWriter, *http.Request){func(w http.ResponseWriter, r *http.Request) {
			silent(w, r)
			close(closed)
		}}}
		func() {
			defer func() { _ = recover() }()
			for range feedClient(t, f).Events.Subscribe(context.Background()) {
				panic("a bug of the consumer")
			}
		}()
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Error("the connection is still open")
		}
	})
	t.Run("silence", func(t *testing.T) {
		noAnswer := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
		f := &feed{script: []func(http.ResponseWriter, *http.Request){silent, noAnswer}}
		var why []error
		opts := SubscribeOptions{OnDisconnect: func(err error) { why = append(why, err) }}
		for range feedClient(t, f).Events.SubscribeWith(context.Background(), opts) { //nolint:revive // to its end
		}
		if len(why) != 2 || !errors.Is(why[0], errFeedSilent) || !errors.Is(why[1], errFeedSilent) || errors.Is(why[0], context.Canceled) {
			t.Errorf("disconnected for %v", why)
		}
	})
	t.Run("quiet feed", func(t *testing.T) {
		var ended time.Time
		var gaps time.Duration
		f := &feed{}
		for range 9 {
			f.script = append(f.script, func(w http.ResponseWriter, _ *http.Request) {
				if !ended.IsZero() {
					gaps += time.Since(ended)
				}
				fmt.Fprint(w, ": keep-alive\n\n")
				w.(http.Flusher).Flush()
				time.Sleep(110 * time.Millisecond)
				ended = time.Now()
			})
		}
		c := feedClient(t, f)
		c.Events.(*eventsService).reconnectMax = 100 * time.Millisecond
		for range c.Events.Subscribe(context.Background()) { //nolint:revive // to its end
		}
		// A wait that never went back would add up to 1+2+4+8+16+32+64+100 ms.
		if gaps > 150*time.Millisecond {
			t.Errorf("waited %v between good connections", gaps)
		}
	})
	t.Run("no feed", func(t *testing.T) {
		f := &feed{script: []func(http.ResponseWriter, *http.Request){func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<html>")
		}, silent}}
		var last error
		for _, err := range feedClient(t, f).Events.Subscribe(context.Background()) {
			last = err
		}
		if last == nil || len(f.lastIDs) != 1 {
			t.Errorf("ended with %v after %d connections", last, len(f.lastIDs))
		}
	})
	t.Run("bad event", func(t *testing.T) {
		f := &feed{script: []func(http.ResponseWriter, *http.Request){send("event: x\ndata: nonsense\n\n"), silent}}
		var last error
		for _, err := range feedClient(t, f).Events.Subscribe(context.Background()) {
			last = err
		}
		if last == nil || len(f.lastIDs) != 1 {
			t.Errorf("ended with %v after %d connections", last, len(f.lastIDs))
		}
	})
}
