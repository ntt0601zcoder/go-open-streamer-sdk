package openstreamer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// EventsService follows the server's live event feed.
type EventsService interface {
	// Subscribe follows the events of these types, or of every type but session.* without one:
	//
	//	for ev, err := range c.Events.Subscribe(ctx, "stream.*", "input.*") {
	//		if err != nil {
	//			return err
	//		}
	//		...
	//	}
	//
	// When the connection ends, it is made again, and the feed resumes after the last event. When events may
	// have been lost in between, because the server restarted or holds them no more, the next event has the
	// type [EventReset]: read again whatever you keep.
	//
	// The loop ends after an error, which is always the last thing it yields: ctx's own when ctx ends, a first
	// connection that fails, or a server that refuses the subscription, such as with a sign-in that ended.
	//
	// The server cuts a subscriber that falls 256 events behind, so hand slow work to another goroutine.
	Subscribe(ctx context.Context, types ...string) iter.Seq2[Event, error]

	// SubscribeWith is [EventsService.Subscribe] with more options.
	SubscribeWith(ctx context.Context, opts SubscribeOptions) iter.Seq2[Event, error]
}

type eventsService struct {
	c *core

	idle                       time.Duration // without a byte, a connection is dead: the server sends one every 15 s
	reconnectMin, reconnectMax time.Duration
}

// SubscribeOptions say what a subscription yields.
type SubscribeOptions struct {
	// Types are event types such as stream.created, families such as stream.*, or *, which is every type
	// but session.*. Empty is *.
	Types []string
	// LastEventID resumes after this event, for a program that starts again. "" starts from now.
	LastEventID string
	// OnDisconnect is called with the reason each time the connection ends and is about to be made again.
	// It may be nil.
	OnDisconnect func(error)
}

func (s *eventsService) Subscribe(ctx context.Context, types ...string) iter.Seq2[Event, error] {
	return s.SubscribeWith(ctx, SubscribeOptions{Types: types})
}

func (s *eventsService) SubscribeWith(ctx context.Context, opts SubscribeOptions) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		last, wait := opts.LastEventID, s.reconnectMin
		conn, err := s.connect(ctx, opts.Types, last)
		if err != nil {
			yield(Event{}, ctxErr(ctx, err))
			return
		}
		for {
			before := last
			end := conn.read(&last, yield)
			conn.close()
			switch {
			case end.stopped:
				return
			case ctx.Err() != nil:
				yield(Event{}, ctx.Err())
				return
			case end.fatal:
				yield(Event{}, end.err)
				return
			}
			if last != before {
				wait = s.reconnectMin
			}
			conn, err = nil, end.err
			for conn == nil {
				if opts.OnDisconnect != nil {
					opts.OnDisconnect(err)
				}
				var e *Error
				if errors.As(err, &e) {
					wait = max(wait, e.RetryAfter)
				}
				// The jitter keeps the clients of a server that restarted from coming back all at once.
				if sleep(ctx, wait+rand.N(wait/4+1)) != nil {
					yield(Event{}, ctx.Err())
					return
				}
				wait = min(wait*2, s.reconnectMax)
				conn, err = s.connect(ctx, opts.Types, last)
				if err != nil && (ctx.Err() != nil || refused(err)) {
					yield(Event{}, ctxErr(ctx, err))
					return
				}
			}
			// Without an event to resume after, the server cannot tell what was missed.
			if last == "" && !yield(Event{Type: EventReset, Data: json.RawMessage("{}")}, nil) {
				conn.close()
				return
			}
		}
	}
}

// refused reports whether asking again would get the same answer.
func refused(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.StatusCode < 500 && e.StatusCode != http.StatusTooManyRequests
}

func ctxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// feedConn is one connection of the feed.
type feedConn struct {
	body   io.ReadCloser
	cancel context.CancelFunc
	idle   time.Duration
}

func (f *feedConn) close() {
	f.cancel()
	_ = f.body.Close() // the connection is given up, whatever it says
}

func (s *eventsService) connect(ctx context.Context, types []string, last string) (*feedConn, error) {
	q := url.Values{}
	if len(types) > 0 {
		q.Set("types", strings.Join(types, ","))
	}
	if last != "" {
		q.Set("last_id", last)
	}
	ctx, cancel := context.WithCancel(ctx)
	resp, err := s.c.send(ctx, call{method: http.MethodGet, path: "/api/v1/events", query: q}) //nolint:bodyclose // feedConn.close does
	if err != nil {
		cancel()
		return nil, err
	}
	return &feedConn{body: resp.Body, cancel: cancel, idle: s.idle}, nil
}

// feedEnd is why a connection's reading ended.
type feedEnd struct {
	stopped bool  // the consumer left the loop
	fatal   bool  // the feed is not to be asked again
	err     error // what the connection ended with
}

var errFeedEnded = errors.New("openstreamer: the server ended the event feed")

// maxFrame bounds one line of the feed. An event is a few KiB.
const maxFrame = 4 << 20

// read yields the connection's events until it ends, and keeps last at the latest one's ID.
func (f *feedConn) read(last *string, yield func(Event, error) bool) feedEnd {
	dead := time.AfterFunc(f.idle, f.cancel)
	defer dead.Stop()
	sc := bufio.NewScanner(f.body)
	sc.Buffer(nil, maxFrame)
	var id, typ string
	var data []byte
	for sc.Scan() {
		dead.Reset(f.idle)
		line := sc.Bytes()
		if len(line) > 0 {
			field, value, _ := bytes.Cut(line, []byte(":"))
			value = bytes.TrimPrefix(value, []byte(" "))
			switch string(field) {
			case "id":
				id = string(value)
			case "event":
				typ = string(value)
			case "data":
				if data != nil {
					data = append(data, '\n')
				}
				data = append(data, value...)
			}
			continue
		}
		if data == nil { // a comment's end
			id, typ = "", ""
			continue
		}
		ev := Event{Type: EventReset, Data: json.RawMessage(data)}
		if typ != string(EventReset) {
			ev = Event{}
			if err := json.Unmarshal(data, &ev); err != nil {
				return feedEnd{fatal: true, err: fmt.Errorf("openstreamer: decode an event of the feed: %w", err)}
			}
		}
		if id != "" {
			*last = id
		}
		id, typ, data = "", "", nil
		dead.Stop() // the consumer may take its time
		if !yield(ev, nil) {
			return feedEnd{stopped: true}
		}
		dead.Reset(f.idle)
	}
	if err := sc.Err(); err != nil {
		return feedEnd{err: fmt.Errorf("openstreamer: read the event feed: %w", err)}
	}
	return feedEnd{err: errFeedEnded}
}
