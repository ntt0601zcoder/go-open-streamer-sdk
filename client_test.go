package openstreamer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestClient(t *testing.T, h http.HandlerFunc, opts ...Option) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	fast := func(c *core) error {
		c.retryBase = time.Millisecond
		return nil
	}
	c, err := New(srv.URL, append([]Option{fast}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewRefuses(t *testing.T) {
	for _, u := range []string{
		"", "127.0.0.1:8081", "ftp://host", "http://", "http://ops:hunter2@host", "http://ops:hunter2@ho st", "http://h?a=b", "http://h#x",
	} {
		_, err := New(u)
		if err == nil {
			t.Errorf("New(%q) worked", u)
		} else if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("New(%q): the error shows the password: %v", u, err)
		}
	}
	for i, opt := range []Option{WithBasicAuth("", "x"), WithSignInToken(""), WithHTTPClient(nil), WithRetries(-1)} {
		if _, err := New("http://h", opt); err == nil {
			t.Errorf("option %d worked", i)
		}
	}
}

func TestCredentials(t *testing.T) {
	var got string
	h := func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		fmt.Fprint(w, "{}")
	}
	c := newTestClient(t, h, WithSignInToken("tok"))
	if _, err := c.System.Me(context.Background()); err != nil || got != "Bearer tok" {
		t.Errorf("sent %q, %v", got, err)
	}
	c = newTestClient(t, h, WithBasicAuth("ops", "hunter2"))
	for _, verb := range []string{"%v", "%+v", "%#v"} {
		if s := fmt.Sprintf(verb, c.System); strings.Contains(s, "hunter2") {
			t.Errorf("%s shows the password: %s", verb, s)
		}
	}
}

func TestBasePathAndEscapes(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.RequestURI
		fmt.Fprint(w, "{}")
	}))
	defer srv.Close()
	c, err := New(srv.URL + "/media/")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := c.VOD.Get(ctx, "vod", "phim/tập 1?#%.ts"); err != nil {
		t.Fatal(err)
	}
	if want := "/media/api/v1/vod/vod/files/phim/t%E1%BA%ADp%201%3F%23%25.ts"; got != want {
		t.Errorf("asked for %s, want %s", got, want)
	}
	if _, err := c.VOD.List(ctx, "vod", "a&b/c"); err != nil {
		t.Fatal(err)
	}
	if want := "/media/api/v1/vod/vod/files?dir=a%26b%2Fc"; got != want {
		t.Errorf("asked for %s, want %s", got, want)
	}

	// A name must never lead to another route.
	got = ""
	for i, err := range []error{
		c.Streams.Delete(ctx, ""), c.Streams.Delete(ctx, ".."), c.VOD.Delete(ctx, "vod", "a/../../b"),
		c.VOD.Delete(ctx, "vod", "/a"), c.Policies.Delete(ctx, "."), c.Assets.Delete(ctx, ""), c.Sessions.Kick(ctx, ""),
		errOf(c.Webhooks.Test(ctx, "")), errOf(c.Streams.Put(ctx, &Stream{})), errOf(c.Streams.Put(ctx, nil)), errOf(c.Policies.Put(ctx, nil)),
	} {
		if err == nil || got != "" {
			t.Errorf("call %d: err %v, sent %q", i, err, got)
		}
	}
	if err := c.Streams.Delete(ctx, "a/b"); err != nil || got != "/media/api/v1/streams/a%2Fb" {
		t.Errorf("sent %q, %v", got, err)
	}
}

func TestError(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/streams/cam1":
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"error":{"code":"invalid_config","message":"the config is invalid","errors":["a","b"]}}`)
		case "/api/v1/streams/gone":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":{"code":"not_found","message":"no such stream"}}`)
		case "/api/v1/me":
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":{"code":"too_many_attempts","message":"wait"}}`)
		case "/api/v1/version":
			fmt.Fprint(w, "<html>a login page</html>")
		default:
			http.NotFound(w, r)
		}
	})
	ctx := context.Background()

	_, err := c.Streams.Put(ctx, &Stream{Name: "cam1"})
	var e *Error
	if !errors.As(err, &e) || e.StatusCode != 422 || e.Code != CodeInvalidConfig || len(e.Errors) != 2 {
		t.Fatalf("got %#v", err)
	}
	if want := "openstreamer: PUT /api/v1/streams/cam1: 422 invalid_config: the config is invalid: a; b"; err.Error() != want {
		t.Errorf("got  %s\nwant %s", err, want)
	}
	if !HasCode(err, CodeConflict, CodeInvalidConfig) || HasCode(err, CodeConflict) || IsNotFound(err) || errors.Is(err, ErrNoRoute) {
		t.Error("the helpers are wrong about invalid_config")
	}

	_, _, err = c.Streams.Get(ctx, "gone")
	if !IsNotFound(err) || errors.Is(err, ErrNoRoute) {
		t.Errorf("a missing stream: %v", err)
	}
	_, err = c.Policies.List(ctx) // a server without the route
	if IsNotFound(err) || !errors.Is(err, ErrNoRoute) {
		t.Errorf("a missing route: %v", err)
	}
	if _, err = c.System.Me(ctx); !errors.As(err, &e) || e.RetryAfter != 7*time.Second {
		t.Errorf("Retry-After: %#v", err)
	}
	if _, err = c.System.Version(ctx); err == nil {
		t.Error("a page that is no JSON was taken")
	}
}

func TestRetries(t *testing.T) {
	var calls atomic.Int32
	status := http.StatusServiceUnavailable
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(status)
			return
		}
		fmt.Fprint(w, "{}")
	})
	ctx := context.Background()
	if _, err := c.System.Me(ctx); err != nil || calls.Load() != 3 {
		t.Errorf("a read: %v after %d calls", err, calls.Load())
	}
	calls.Store(0)
	if _, err := c.Config.Reload(ctx); err == nil || calls.Load() != 1 {
		t.Errorf("a write: %v after %d calls", err, calls.Load())
	}
	calls.Store(0)
	status = http.StatusInternalServerError
	if _, err := c.System.Me(ctx); err == nil || calls.Load() != 1 {
		t.Errorf("a 500: %v after %d calls", err, calls.Load())
	}
}

func TestRedirectedWriteFails(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/moved") {
			fmt.Fprint(w, "{}")
			return
		}
		http.Redirect(w, r, "/moved", http.StatusMovedPermanently)
	})
	if _, err := c.Config.Reload(context.Background()); err == nil {
		t.Error("a redirected write looks like one that worked")
	}
	if _, err := c.System.Me(context.Background()); err != nil {
		t.Errorf("a redirected read: %v", err)
	}
}

func TestRedirectKeepsTheCredentials(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		leaked = true
		fmt.Fprint(w, "{}")
	}))
	defer other.Close()
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}, WithBasicAuth("ops", "hunter2"))
	if _, err := c.System.Me(context.Background()); err == nil || leaked || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("another server was asked: %t, %v", leaked, err)
	}

	parse := func(s string) *url.URL {
		u, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	if origin(parse("https://Host/a")) != origin(parse("https://host:443/b")) || origin(parse("https://h")) == origin(parse("http://h")) {
		t.Error("origin compares wrongly")
	}
}

func TestWeakTags(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("ETag", `W/"a"`) // as nginx with gzip
		fmt.Fprint(w, `{"name":"a"}`)
	})
	if _, etag, err := c.Streams.Get(context.Background(), "a"); err != nil || etag != `"a"` {
		t.Errorf("%q, %v", etag, err)
	}
}

func TestSecretsAreNotPrinted(t *testing.T) {
	tok, in := Token{Token: "hunter2"}, SignedIn{Token: "hunter2", Me: Me{Name: "ops"}}
	for _, v := range []any{tok, &tok, in, &in, []Token{tok}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			if s := fmt.Sprintf(verb, v); strings.Contains(s, "hunter2") || !strings.Contains(s, Mask) {
				t.Errorf("%s of %T prints %s", verb, v, s)
			}
		}
	}
	if b, err := json.Marshal(tok); err != nil || !strings.Contains(string(b), "hunter2") {
		t.Errorf("%s, %v", b, err)
	}
}

func TestConditions(t *testing.T) {
	var got http.Header
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header
		w.Header().Set("ETag", `"new"`)
		switch {
		case r.Header.Get("If-None-Match") == `"new"`:
			w.WriteHeader(http.StatusNotModified)
		case r.Method == http.MethodPut:
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, "{}")
		default:
			fmt.Fprint(w, "{}")
		}
	})
	ctx := context.Background()
	res, err := c.Streams.Put(ctx, &Stream{Name: "a"}, IfMatch(`"old"`))
	if err != nil || got.Get("If-Match") != `"old"` || res.ETag != `"new"` {
		t.Errorf("%+v, %v, sent %q", res, err, got.Get("If-Match"))
	}
	up, err := c.Assets.Put(ctx, "a.png", strings.NewReader("x"), IfAbsent())
	if err != nil || got.Get("If-None-Match") != "*" || !up.Created {
		t.Errorf("%+v, %v, sent %q", up, err, got.Get("If-None-Match"))
	}
	if _, _, err := c.Config.Get(ctx, IfNoneMatch(`"new"`)); !errors.Is(err, ErrNotModified) {
		t.Errorf("a config that did not change: %v", err)
	}
	d, err := c.Assets.Get(ctx, "a.png", ByteRange(5, 10))
	if err != nil || got.Get("Range") != "bytes=5-14" || d.ETag != `"new"` || d.Size != 2 {
		t.Errorf("%+v, %v, sent %q", d, err, got.Get("Range"))
	}
	d.Close()
	if d, err = c.Assets.Get(ctx, "a.png", ByteRange(5, -1)); err != nil || got.Get("Range") != "bytes=5-" {
		t.Errorf("%v, sent %q", err, got.Get("Range"))
	}
	d.Close()

	// An empty tag is what a program has when it lost the real one: never an unconditional write.
	got = nil
	for i, err := range []error{
		errOf(c.Streams.Put(ctx, &Stream{Name: "a"}, IfMatch(""))), c.Streams.Delete(ctx, "a", IfMatch("")),
		errOf(c.Config.Put(ctx, nil, "")), errOf2(c.Config.Get(ctx, IfNoneMatch(""))), errOf(c.Assets.Get(ctx, "a.png", ByteRange(0, 0))),
	} {
		if err == nil || got != nil {
			t.Errorf("call %d: err %v, sent %v", i, err, got)
		}
	}
}

func TestUnknownFieldsAreNotDropped(t *testing.T) {
	var puts int
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			puts++
		}
		if strings.Contains(r.URL.Path, "policies") {
			fmt.Fprint(w, `{"code":"p","deny_moons":["io"]}`)
			return
		}
		fmt.Fprint(w, `{"name":"a","outputs":{"hls":true,"hologram":true}}`)
	})
	ctx := context.Background()
	st, _, err := c.Streams.Get(ctx, "a")
	if err != nil || !st.Outputs.HLS {
		t.Fatalf("%+v, %v", st, err)
	}
	if _, err := c.Streams.Put(ctx, st); !errors.Is(err, ErrUnknownFields) {
		t.Errorf("Streams.Put: %v", err)
	}
	p, _, err := c.Policies.Get(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Policies.Put(ctx, p); !errors.Is(err, ErrUnknownFields) {
		t.Errorf("Policies.Put: %v", err)
	}
	if puts != 0 {
		t.Errorf("%d writes were sent", puts)
	}
}

// TestStreamRoundTrip holds a document to come back as it was, where an absent value and a zero one differ.
func TestStreamRoundTrip(t *testing.T) {
	for _, doc := range []string{
		`{"name":"a"}`,
		`{"name":"a","audio_language":"","playback_policy":""}`,
		`{"name":"a","transcode":{}}`,
		`{"name":"a","transcode":{"renditions":[]}}`,
		`{"name":"a","transcode":{"renditions":[{"label":"x","b_frames":0}],"watermark":{"text":"t","margin_x_pct":0}}}`,
		`{"name":"a","thumbnail":{},"dvr":{"retention_hours":1,"renditions":"first"},"live":{},"outputs":{}}`,
		`{"name":"a","dvr":{"renditions":["x","y"]}}`,
		`{"name":"a","inputs":[{"url":"https://h/a","program":1,"pids":[256],"headers":{"X-Key":"xxxxx"},"timeout_sec":5}]}`,
	} {
		var st Stream
		if err := json.Unmarshal([]byte(doc), &st); err != nil {
			t.Errorf("%s: %v", doc, err)
			continue
		}
		b, err := json.Marshal(&st)
		if err != nil || string(b) != doc || st.unknown {
			t.Errorf("got  %s, %v, unknown %t\nwant %s", b, err, st.unknown, doc)
		}
	}
	var r DVRRenditions
	if json.Unmarshal([]byte("3"), &r) == nil {
		t.Error("a number was taken for dvr.renditions")
	}
}

type closeCounter struct {
	io.Reader
	closed bool
}

func (c *closeCounter) Close() error {
	c.closed = true
	return nil
}

func TestUploadLeavesTheReaderOpen(t *testing.T) {
	var got string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		fmt.Fprint(w, "{}")
	})
	r := &closeCounter{Reader: strings.NewReader("bytes")}
	if _, err := c.VOD.Put(context.Background(), "vod", "a.ts", r); err != nil || got != "bytes" || r.closed {
		t.Errorf("err %v, sent %q, closed %t", err, got, r.closed)
	}
}

// slowReader takes its time over each Read, as a pipe or a network disk does.
type slowReader struct{ *strings.Reader }

func (r *slowReader) Read(p []byte) (int, error) {
	time.Sleep(time.Millisecond)
	return r.Reader.Read(p)
}

// TestUploadIsOverWhenPutReturns: a caller may use the reader again after a refusal that came early.
func TestUploadIsOverWhenPutReturns(t *testing.T) {
	want := strings.Repeat("0123456789abcdef", 1<<16) // more than a server reads after a refusal
	var refuse atomic.Bool
	var got string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if refuse.CompareAndSwap(true, false) {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		fmt.Fprint(w, "{}")
	})
	ctx := context.Background()
	for range 10 {
		refuse.Store(true)
		r := &slowReader{strings.NewReader(want)}
		if _, err := c.VOD.Put(ctx, "vod", "a.ts", r); err == nil {
			t.Fatal("the upload was not refused")
		}
		if _, err := r.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		if _, err := c.VOD.Put(ctx, "vod", "a.ts", r); err != nil || got != want {
			t.Fatalf("the second upload: %v, %d bytes, right %t", err, len(got), got == want)
		}
	}
}

func TestUploadOfABlockedReader(t *testing.T) {
	c := newTestClient(t, func(_ http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body) })
	r, w := io.Pipe()
	defer w.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Assets.Put(ctx, "a.png", r); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
	if _, err := c.Assets.Put(ctx, "a.png", nil); err == nil {
		t.Error("a nil reader was taken")
	}
}

func TestUploadSize(t *testing.T) {
	var size int64
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		size = r.ContentLength
		_, _ = io.Copy(io.Discard, r.Body)
		fmt.Fprint(w, "{}")
	})
	for i, tt := range []struct {
		r    io.Reader
		want int64
	}{
		{strings.NewReader("abc"), 3},
		{bytes.NewReader([]byte("abc")), 3},
		{bytes.NewBufferString("abc"), 3},
		{&slowReader{strings.NewReader("abc")}, -1},
	} {
		if _, err := c.Assets.Put(context.Background(), "a.png", tt.r); err != nil || size != tt.want {
			t.Errorf("reader %d: %v, size %d, want %d", i, err, size, tt.want)
		}
	}
}

func TestQueries(t *testing.T) {
	var got string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RawQuery
		fmt.Fprint(w, "{}")
	})
	ctx := context.Background()
	_, err := c.Sessions.List(ctx, &SessionFilter{Stream: "a", Output: OutputHLS, Direction: DirectionPlay, Limit: 5})
	if err != nil || got != "direction=play&limit=5&output=hls&stream=a" {
		t.Errorf("%v, sent %q", err, got)
	}
	_, err = c.Streams.DVR(ctx, "a", &DVROptions{From: time.Unix(10, 0), To: time.Unix(20, 0), Limit: 3})
	if err != nil || got != "from=10&limit=3&to=20" {
		t.Errorf("%v, sent %q", err, got)
	}
}

// loud wraps one method of a service, as the documentation of Client shows.
type loud struct {
	StreamsService
	deleted []string
}

func (l *loud) Delete(ctx context.Context, name string, opts ...WriteOption) error {
	l.deleted = append(l.deleted, name)
	return l.StreamsService.Delete(ctx, name, opts...)
}

func TestServicesCanBeReplaced(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprint(w, `{"streams":[{"name":"a"}]}`)
	})
	l := &loud{StreamsService: c.Streams}
	c.Streams = l
	ctx := context.Background()
	if err := c.Streams.Delete(ctx, "a"); err != nil || len(l.deleted) != 1 {
		t.Errorf("%v, %q", err, l.deleted)
	}
	if list, err := c.Streams.List(ctx); err != nil || len(list.Streams) != 1 {
		t.Errorf("%+v, %v", list, err)
	}
}
