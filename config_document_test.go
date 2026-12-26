package openstreamer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const configText = `# The config of edge-1.
version: 1
server:
  http:
    listen: ":8080" # the players
  log: {}

# Who may call the API.
users:
  # The operator.
  - name: ops
    role: editor
    password: xxxxx
  - name: grafana
    role: viewer
    password: xxxxx
sessions:
policies:
  - code: office
    name: ops
streams:
  - name: cam1
    transcode:
      renditions:
        - label: 720p
          height: 720
`

func TestConfigDocument(t *testing.T) {
	doc, err := ParseConfig([]byte(configText))
	if err != nil {
		t.Fatal(err)
	}
	if text, err := doc.Text(); err != nil || string(text) != configText {
		t.Errorf("no edit changed the text: %v\n%s", err, text)
	}
	for _, set := range []struct {
		path  string
		value any
	}{
		{"server.http.listen", ":80"},
		{"server.log.level", "debug"},
		{"sessions.idle_timeout_sec", 60},
		{"sessions.trusted_proxies", []string{"10.0.0.0/8"}},
		{"users[grafana].role", "token"},
		{"users[minter]", map[string]any{"role": "token", "password": "123"}},
		{"policies[office].allow_ips", []string{"192.0.2.0/24"}},
		{"streams[cam1].transcode.renditions[720p].height", 480},
		{"templates[news]", Template{Outputs: &Outputs{HLS: true}, Transcode: &Transcode{Renditions: []Rendition{}}}},
		{"webhooks.targets[audit.v2]", map[string]any{"file": "/var/log/a.jsonl"}},
	} {
		if err := doc.Set(set.path, set.value); err != nil {
			t.Errorf("Set(%s): %v", set.path, err)
		}
	}
	if err := doc.Delete("users[ops].password"); err != nil {
		t.Error(err)
	}
	want := `# The config of edge-1.
version: 1
server:
  http:
    listen: :80 # the players
  log:
    level: debug
# Who may call the API.
users:
  # The operator.
  - name: ops
    role: editor
  - name: grafana
    role: token
    password: xxxxx
  - name: minter
    password: "123"
    role: token
sessions:
  idle_timeout_sec: 60
  trusted_proxies:
    - 10.0.0.0/8
policies:
  - code: office
    name: ops
    allow_ips:
      - 192.0.2.0/24
streams:
  - name: cam1
    transcode:
      renditions:
        - label: 720p
          height: 480
templates:
  - name: news
    transcode:
      renditions: []
    outputs:
      hls: true
webhooks:
  targets:
    - name: audit.v2
      file: /var/log/a.jsonl
`
	if text, err := doc.Text(); err != nil || string(text) != want {
		t.Errorf("%v\ngot:\n%s\nwant:\n%s", err, text, want)
	}

	var tmpl Template
	if err := doc.Get("templates[news]", &tmpl); err != nil || !tmpl.Outputs.HLS || tmpl.Transcode.Renditions == nil {
		t.Errorf("%+v, %v", tmpl, err)
	}
	var st Stream
	if err := doc.Get("streams[cam1]", &st); err != nil || st.Transcode.Renditions[0].Height != 480 {
		t.Errorf("%+v, %v", st, err)
	}
	for _, path := range []string{"users[ops]", "users[grafana]", "users[minter]", "sessions"} {
		if err := doc.Delete(path); err != nil {
			t.Error(err)
		}
	}
	if text, _ := doc.Text(); !strings.Contains(string(text), "\nusers: []\n") || strings.Contains(string(text), "sessions") {
		t.Errorf("after the deletes:\n%s", text)
	}
}

func TestConfigDocumentRefuses(t *testing.T) {
	doc, err := ParseConfig([]byte(configText))
	if err != nil {
		t.Fatal(err)
	}
	var v any
	for _, path := range []string{"", ".", "a.", ".a", "a..b", "users[]", "users[ops", "users[a][b]", "users.0", "a b", "Users"} {
		if doc.Get(path, &v) == nil || doc.Set(path, 1) == nil || doc.Delete(path) == nil {
			t.Errorf("the path %q was taken", path)
		}
	}
	for name, err := range map[string]error{
		"get":           doc.Get("sessions.geoip_db", &v),
		"get entry":     doc.Get("users[nobody]", &v),
		"delete":        doc.Delete("server.rtmp"),
		"delete entry":  doc.Delete("webhooks.targets[x]"),
		"set in absent": doc.Set("users[nobody].role", "editor"),
		"set in none":   doc.Set("webhooks.targets[x].url", "https://h"),
	} {
		if !errors.Is(err, ErrNoConfigKey) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, err := range map[string]error{
		"under a scalar":  doc.Set("version.x", 1),
		"entry of a map":  doc.Set("server[x]", map[string]any{}),
		"scalar entry":    doc.Set("users[x]", "x"),
		"null":            doc.Set("sessions", nil),
		"not encodable":   doc.Set("sessions", func() {}),
		"get wrong shape": doc.Get("users", new(int)),
	} {
		if err == nil || errors.Is(err, ErrNoConfigKey) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if text, _ := doc.Text(); string(text) != configText {
		t.Errorf("a refused edit changed the text:\n%s", text)
	}
	for _, text := range []string{"", "- a\n", "a: [\n", "just text"} {
		if _, err := ParseConfig([]byte(text)); err == nil {
			t.Errorf("ParseConfig(%q) worked", text)
		}
	}
}

// contested is a server whose document someone else writes just before the first writes of the client.
type contested struct {
	rivals int // writes still to come from someone else
	tag    int
	doc    string
	puts   int
}

func (s *contested) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		s.puts++
		if s.rivals > 0 {
			s.rivals--
			s.tag++
		}
		if r.Header.Get("If-Match") != fmt.Sprintf(`"%d"`, s.tag) {
			w.WriteHeader(http.StatusPreconditionFailed)
			fmt.Fprint(w, `{"error":{"code":"precondition_failed","message":"changed"}}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		s.doc, s.tag = string(b), s.tag+1
		fmt.Fprint(w, `{"applied":"metadata"}`)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, s.tag))
	fmt.Fprint(w, s.doc)
}

func TestUpdate(t *testing.T) {
	ctx := context.Background()
	s := &contested{rivals: 2, doc: `{"name":"cam1","title":"old","outputs":{"hls":true}}`}
	c := newTestClient(t, s.ServeHTTP)
	edits := 0
	res, err := c.Streams.Update(ctx, "cam1", func(st *Stream) error {
		edits++
		st.Title = "new"
		return nil
	})
	if err != nil || res.Applied != AppliedMetadata || edits != 3 || s.doc != `{"name":"cam1","title":"new","outputs":{"hls":true}}` {
		t.Errorf("%+v, %v after %d edits: %s", res, err, edits, s.doc)
	}

	s.rivals, s.puts = 100, 0
	if _, err := c.Streams.Update(ctx, "cam1", func(*Stream) error { return nil }); !HasCode(err, CodePreconditionFailed) || s.puts != updateAttempts {
		t.Errorf("a document that never rests: %v after %d writes", err, s.puts)
	}

	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := c.Streams.Update(short, "cam1", func(*Stream) error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a context that ends: %v", err)
	}

	s.rivals, s.puts = 0, 0
	stop := errors.New("stop")
	if _, err := c.Streams.Update(ctx, "cam1", func(*Stream) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("the edit's error: %v", err)
	}
	// The edit's own refused write is no race that this one lost.
	inner, runs := &Error{StatusCode: 412, Code: CodePreconditionFailed}, 0
	if _, err := c.Streams.Update(ctx, "cam1", func(*Stream) error { runs++; return inner }); !errors.Is(err, inner) || runs != 1 {
		t.Errorf("the edit's own 412: %v after %d runs", err, runs)
	}
	rename := func(st *Stream) error {
		st.Name = "cam2"
		return nil
	}
	if _, err := c.Streams.Update(ctx, "cam1", rename); err == nil {
		t.Error("an update renamed a stream")
	}
	if s.puts != 0 {
		t.Errorf("%d writes were sent", s.puts)
	}

	s = &contested{rivals: 1, doc: `{"code":"p","deny_ips":["192.0.2.7"]}`}
	c = newTestClient(t, s.ServeHTTP)
	_, err = c.Policies.Update(ctx, "p", func(p *Policy) error {
		p.DenyIPs = append(p.DenyIPs, "192.0.2.8")
		return nil
	})
	if err != nil || s.doc != `{"code":"p","deny_ips":["192.0.2.7","192.0.2.8"]}` {
		t.Errorf("%v: %s", err, s.doc)
	}

	s = &contested{rivals: 1, doc: "version: 1 # one\nserver:\n  log:\n    level: info\n"}
	c = newTestClient(t, s.ServeHTTP)
	_, err = c.Config.Update(ctx, func(cfg *ConfigDocument) error { return cfg.Set("server.log.level", "debug") })
	if err != nil || s.doc != "version: 1 # one\nserver:\n  log:\n    level: debug\n" {
		t.Errorf("%v: %s", err, s.doc)
	}
}

func openConfig(t *testing.T, text string) *ConfigDocument {
	t.Helper()
	doc, err := ParseConfig([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// TestConfigDocumentKeepsUnknownFields: a stale SDK that reads a part and writes it back drops nothing.
func TestConfigDocumentKeepsUnknownFields(t *testing.T) {
	const text = `policies:
  - code: p
    deny_asn: [1]
streams:
  - name: s
    future: 1
    outputs: {hls: true, whep: true}
templates:
  - name: t
    live: {future: 1}
`
	doc := openConfig(t, text)
	var (
		p  Policy
		ps []Policy
		st *Stream
		tm Template
		o  Outputs
	)
	for path, v := range map[string]any{
		"policies[p]": &p, "policies": &ps, "streams[s]": &st, "templates[t]": &tm, "streams[s].outputs": &o,
	} {
		if err := doc.Get(path, v); err != nil {
			t.Fatal(err)
		}
		if err := doc.Set(path, v); !errors.Is(err, ErrUnknownFields) {
			t.Errorf("Set(%s): %v", path, err)
		}
	}
	if got, _ := doc.Text(); string(got) != text {
		t.Errorf("a refused edit changed the text:\n%s", got)
	}
	// A map has a place for every field, and so has a path to one key.
	m := map[string]any{}
	if err := errors.Join(doc.Get("policies[p]", &m), doc.Set("policies[p]", m), doc.Set("policies[p].deny_ips", []string{"192.0.2.7"})); err != nil {
		t.Error(err)
	}
	if got, _ := doc.Text(); !strings.Contains(string(got), "deny_asn:") {
		t.Errorf("a field is lost:\n%s", got)
	}
}

func TestConfigDocumentDates(t *testing.T) {
	doc := openConfig(t, "streams:\n  - name: s\n    title: 2026-01-01\n    tags: [2026-02-03, 2026-02-03 04:05:06]\n")
	var st Stream
	if err := errors.Join(doc.Get("streams[s]", &st), doc.Set("streams[s]", st)); err != nil {
		t.Fatal(err)
	}
	var again Stream
	if err := doc.Get("streams[s]", &again); err != nil || again.Title != "2026-01-01" || strings.Join(again.Tags, ",") != "2026-02-03,2026-02-03 04:05:06" {
		t.Errorf("%+v, %v", again, err)
	}
}

func TestConfigDocumentEntries(t *testing.T) {
	const text = `users:
  - name: a
  - name: b
    streams:
streams:
  - name: s
    inputs:
      - url: udp://:5000
    dvr:
      renditions: [720p]
    outputs:
      push:
        - url: rtmp://h/a
`
	doc := openConfig(t, text)
	push := map[string]any{"url": "rtmp://h/b"}
	for name, err := range map[string]error{
		"rename":                doc.Set("users[a]", map[string]any{"name": "b"}),
		"append another name":   doc.Set("users[c]", map[string]any{"name": "b"}),
		"name of another type":  doc.Set("users[c]", map[string]any{"name": nil}),
		"index of an input":     doc.Set("streams[s].inputs[0]", push),
		"index of a push":       doc.Set("streams[s].outputs.push[0]", push),
		"entry of a plain list": doc.Set("streams[s].dvr.renditions[720p]", map[string]any{}),
		"get by index":          doc.Get("streams[s].inputs[0]", &push),
	} {
		if err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if got, _ := doc.Text(); string(got) != text {
		t.Errorf("a refused edit changed the text:\n%s", got)
	}
	names := []string{"kept"}
	if err := doc.Get("users[b].streams", &names); !errors.Is(err, ErrNoConfigKey) {
		t.Errorf("a null value: %v, %v", names, err)
	}
	if err := doc.Set("streams[s].outputs.push[backup]", push); err != nil {
		t.Error(err)
	}
	if err := doc.Set("streams[2026]", map[string]any{}); err != nil {
		t.Errorf("a stream may have a name of digits: %v", err)
	}
	if err := doc.Get("streams[2026]", new(Stream)); err != nil {
		t.Error(err)
	}
	if _, err := ParseConfig([]byte("a: 1\n---\nb: 2\n")); err == nil {
		t.Error("ParseConfig dropped a second document")
	}
	if _, err := ParseConfig([]byte("---\na: 1\n...\n")); err != nil {
		t.Error(err)
	}
}
