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
