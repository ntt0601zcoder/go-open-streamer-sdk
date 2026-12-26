package openstreamer_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	openstreamer "github.com/ntt0601zcoder/go-open-streamer-sdk"
	"github.com/ntt0601zcoder/go-open-streamer-sdk/token"
	"github.com/ntt0601zcoder/go-open-streamer-sdk/webhook"
)

const (
	password     = "integration-password"
	tokenSecret  = "integration-token-secret"
	policySecret = "integration-policy-secret"
	hookSecret   = "integration-hook-secret"
)

// server is a real openstreamer, run from the binary OPENSTREAMER_BIN.
type server struct {
	bin, dir, config, api string
	cmd                   *exec.Cmd
	log                   *bytes.Buffer
}

func startServer(t *testing.T, hookURL string) *server {
	t.Helper()
	bin := os.Getenv("OPENSTREAMER_BIN")
	if bin == "" {
		t.Skip("OPENSTREAMER_BIN is not set: see CONTRIBUTING.md")
	}
	hash := exec.CommandContext(context.Background(), bin, "hash-password")
	hash.Stdin = strings.NewReader(password + "\n")
	hashed, err := hash.Output()
	if err != nil {
		t.Fatal(err)
	}
	s := &server{bin: bin, dir: t.TempDir(), api: "127.0.0.1:" + freePort(t)}
	for _, d := range []string{"vod", "assets"} {
		if err := os.Mkdir(filepath.Join(s.dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	s.config = filepath.Join(s.dir, "openstreamer.yaml")
	text := fmt.Sprintf(`version: 1
server:
  http:
    listen: "127.0.0.1:0"
  api:
    listen: %q
  assets_dir: %s/assets
  log:
    level: info # quiet
users:
  - name: ops
    role: editor
    password: %q
vod:
  - name: library
    path: %s/vod
sessions:
  token_secret: %s
webhooks:
  targets:
    - name: hook
      url: %s
      secret: %s
      batch_wait_ms: 1
streams: []
`, s.api, s.dir, strings.TrimSpace(string(hashed)), s.dir, tokenSecret, hookURL, hookSecret)
	if err := os.WriteFile(s.config, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	s.start(t)
	t.Cleanup(func() {
		s.stop()
		if t.Failed() {
			t.Logf("the server's log:\n%s", s.log)
		}
	})
	return s
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

func (s *server) start(t *testing.T) {
	t.Helper()
	s.cmd, s.log = exec.CommandContext(context.Background(), s.bin, "-config", s.config), new(bytes.Buffer)
	s.cmd.Stdout, s.cmd.Stderr = s.log, s.log
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c, err := openstreamer.New("http://" + s.api)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the server to answer", func() bool { return c.System.Health(context.Background()) == nil })
}

func (s *server) stop() {
	_ = s.cmd.Process.Signal(os.Interrupt)
	_ = s.cmd.Wait()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited too long for %s", what)
		}
	}
}

// journal keeps events from another goroutine.
type journal struct {
	mu     sync.Mutex
	events []openstreamer.Event
}

func (j *journal) add(evs ...openstreamer.Event) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.events = append(j.events, evs...)
}

func (j *journal) has(typ openstreamer.EventType, stream string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.ContainsFunc(j.events, func(ev openstreamer.Event) bool { return ev.Type == typ && ev.Stream == stream })
}

func TestIntegration(t *testing.T) {
	var hooked, fed journal
	hook, err := webhook.NewHandler(func(_ context.Context, evs []openstreamer.Event) error {
		hooked.add(evs...)
		return nil
	}, hookSecret)
	if err != nil {
		t.Fatal(err)
	}
	receiver := httptest.NewServer(hook)
	defer receiver.Close()
	s := startServer(t, receiver.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := openstreamer.New("http://"+s.api, openstreamer.WithBasicAuth("ops", password))
	if err != nil {
		t.Fatal(err)
	}
	version, err := c.System.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}
	version, _, _ = strings.Cut(version, "-") // of a build that is no release
	since := func(v string) bool { return version >= v }
	t.Logf("Open Streamer %s", version)
	if version < openstreamer.MinServerVersion {
		t.Errorf("it is older than %s", openstreamer.MinServerVersion)
	}
	me, err := c.System.Me(ctx)
	if err != nil || me.Role != openstreamer.RoleEditor || me.Endpoints.HTTP == 0 {
		t.Fatalf("Me: %+v, %v", me, err)
	}

	// The event feed runs over everything below, a restart of the server included.
	feedCtx, stopFeed := context.WithCancel(ctx)
	defer stopFeed()
	feedDone := make(chan error, 1)
	go func() {
		var last error
		for ev, err := range c.Events.Subscribe(feedCtx) {
			if last = err; err == nil {
				fed.add(ev)
			}
		}
		feedDone <- last
	}()

	t.Run("sign in", func(t *testing.T) {
		in, err := c.System.SignIn(ctx)
		if !since("v2.0.2") {
			if !errors.Is(err, openstreamer.ErrNoRoute) {
				t.Errorf("an old server: %v", err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		signed, err := openstreamer.New("http://"+s.api, openstreamer.WithSignInToken(in.Token))
		if err != nil {
			t.Fatal(err)
		}
		if m, err := signed.System.Me(ctx); err != nil || m.Name != "ops" {
			t.Errorf("%+v, %v", m, err)
		}
		if err := signed.System.SignOut(ctx); err != nil {
			t.Error(err)
		}
		if _, err := signed.System.Me(ctx); !openstreamer.HasCode(err, openstreamer.CodeUnauthorized) {
			t.Errorf("after the sign-out: %v", err)
		}
	})

	t.Run("wrong password", func(t *testing.T) {
		bad, err := openstreamer.New("http://"+s.api, openstreamer.WithBasicAuth("ops", "a wrong password"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := bad.System.Me(ctx); !openstreamer.HasCode(err, openstreamer.CodeUnauthorized) {
			t.Error(err)
		}
	})

	t.Run("streams", func(t *testing.T) {
		res, err := c.Streams.Put(ctx, &openstreamer.Stream{
			Name:    "cam1",
			Inputs:  []openstreamer.Input{{URL: "rtsp://user:camera-password@127.0.0.1:1/a"}, {URL: "rtsp://127.0.0.1:1/b"}},
			Outputs: &openstreamer.Outputs{HLS: true, PlayAuth: true},
		})
		if err != nil || res.Applied != openstreamer.AppliedCreated || res.ETag == "" {
			t.Fatalf("%+v, %v", res, err)
		}
		st, etag, err := c.Streams.Get(ctx, "cam1")
		if err != nil || etag != res.ETag || !strings.Contains(st.Inputs[0].URL, openstreamer.Mask) {
			t.Errorf("%+v, %q, %v", st, etag, err)
		}
		// A part of the document alone, with the masked password written back.
		res, err = c.Streams.Update(ctx, "cam1", func(st *openstreamer.Stream) error {
			st.Outputs.DASH = true
			return nil
		})
		if err != nil || res.Applied != openstreamer.AppliedOutputs || !res.Stream.Outputs.HLS {
			t.Errorf("%+v, %v", res, err)
		}
		// What Update is for: a Put of a part drops the rest.
		if res, err := c.Streams.Put(ctx, &openstreamer.Stream{Name: "part", Inputs: st.Inputs[1:], Outputs: st.Outputs}); err != nil || !res.Stream.Outputs.HLS {
			t.Errorf("%+v, %v", res, err)
		}
		if res, err := c.Streams.Put(ctx, &openstreamer.Stream{Name: "part", Inputs: st.Inputs[1:]}); err != nil || res.Stream.Outputs != nil {
			t.Errorf("a Put kept what it left out: %+v, %v", res, err)
		}
		if err := c.Streams.Delete(ctx, "part"); err != nil {
			t.Error(err)
		}
		if text, err := os.ReadFile(s.config); err != nil || !strings.Contains(string(text), "camera-password") {
			t.Errorf("the update lost the password: %v", err)
		}
		if _, err := c.Streams.Put(ctx, st, openstreamer.IfMatch(etag)); !openstreamer.HasCode(err, openstreamer.CodePreconditionFailed) {
			t.Errorf("a write with an old tag: %v", err)
		}
		if _, err := c.Streams.Put(ctx, &openstreamer.Stream{Name: "bad", Inputs: []openstreamer.Input{{URL: "nonsense"}}}); !openstreamer.HasCode(err, openstreamer.CodeInvalidConfig, openstreamer.CodeInvalidSpec) {
			t.Errorf("a bad stream: %v", err)
		}
		if _, _, err := c.Streams.Get(ctx, "nobody"); !openstreamer.IsNotFound(err) {
			t.Errorf("a missing stream: %v", err)
		}
		status, err := c.Streams.Status(ctx, "cam1")
		if err != nil || status.Name != "cam1" || len(status.Inputs) != 2 {
			t.Errorf("%+v, %v", status, err)
		}
		if all, err := c.Streams.Statuses(ctx); err != nil || len(all) != 1 {
			t.Errorf("%+v, %v", all, err)
		}
		if _, err := c.Streams.Resolved(ctx, "cam1"); err != nil {
			t.Error(err)
		}
		if info, err := c.Streams.DVR(ctx, "cam1", &openstreamer.DVROptions{From: time.Unix(1, 0)}); err != nil || info.Enabled {
			t.Errorf("%+v, %v", info, err)
		}

		meta := &openstreamer.Stream{Name: "meta", Title: "Cổng <trước>", Tags: []string{"a"}, Disabled: true, Inputs: st.Inputs[1:]}
		_, err = c.Streams.Put(ctx, meta)
		if _, rerr := c.Streams.Restart(ctx, "cam1"); since("v2.0.1") {
			if err != nil || rerr != nil {
				t.Errorf("a title: %v; a restart: %v", err, rerr)
			}
			if err := c.Streams.Delete(ctx, "meta", openstreamer.IfMatch(openstreamer.AnyETag)); err != nil {
				t.Error(err)
			}
		} else if !openstreamer.HasCode(err, openstreamer.CodeBadRequest) || !errors.Is(rerr, openstreamer.ErrNoRoute) {
			t.Errorf("an old server: a title: %v; a restart: %v", err, rerr)
		}
	})

	t.Run("tokens", func(t *testing.T) {
		play := func(tok string) int {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet,
				fmt.Sprintf("http://127.0.0.1:%d/live/cam1/hls/index.m3u8?token=%s", me.Endpoints.HTTP, tok), nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			return resp.StatusCode
		}
		exp := token.ExpiresAfter(time.Now(), time.Hour)
		own, err := token.Sign([]byte(tokenSecret), token.Claims{Action: token.Play, Stream: "cam1", Expires: exp, ID: "v"})
		if err != nil {
			t.Fatal(err)
		}
		// The camera does not exist, so a player that is let in gets another refusal than 403.
		if none, signed := play(""), play(own); none != http.StatusForbidden || signed == http.StatusForbidden {
			t.Errorf("without a token %d, with one of the SDK %d", none, signed)
		}
		minted, err := c.Streams.MintToken(ctx, "cam1", openstreamer.TokenRequest{TTLSec: 60, ID: "x"})
		if err != nil {
			t.Fatal(err)
		}
		claims, err := token.Verify([]byte(tokenSecret), token.Play, "cam1", minted.Token, time.Now())
		if err != nil || claims.ID != "x" || !claims.Expires.Equal(minted.ExpiresAt) {
			t.Errorf("a token of the server: %+v, %v", claims, err)
		}

		if !since("v2.0.1") {
			return
		}
		byPolicy, err := token.SignPolicy([]byte(policySecret), "cam1", exp)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Policies.Put(ctx, &openstreamer.Policy{Code: "members", RequireToken: true, TokenSecret: policySecret}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Streams.Update(ctx, "cam1", func(st *openstreamer.Stream) error {
			st.Outputs.PlayAuth, st.PlaybackPolicy = false, openstreamer.Ptr("members")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if none, signed := play(""), play(byPolicy); none != http.StatusForbidden || signed == http.StatusForbidden {
			t.Errorf("under a policy: without a token %d, with one of the SDK %d", none, signed)
		}
	})

	t.Run("policies", func(t *testing.T) {
		if !since("v2.0.1") {
			if _, err := c.Policies.List(ctx); !errors.Is(err, openstreamer.ErrNoRoute) {
				t.Errorf("an old server: %v", err)
			}
			return
		}
		res, err := c.Policies.Update(ctx, "members", func(p *openstreamer.Policy) error {
			p.DenyIPs = []string{"192.0.2.7"}
			return nil
		})
		if err != nil || res.Applied != openstreamer.PolicyUpdated || res.Policy.TokenSecret != openstreamer.Mask {
			t.Errorf("%+v, %v", res, err)
		}
		st, err := c.Policies.Status(ctx, "members")
		if err != nil || !slices.Equal(st.Streams, []string{"cam1"}) || st.Refused["invalid"] == 0 {
			t.Errorf("%+v, %v", st, err)
		}
		if err := c.Policies.Delete(ctx, "members"); !openstreamer.HasCode(err, openstreamer.CodePolicyInUse) {
			t.Errorf("a policy in use: %v", err)
		}
	})

	t.Run("config", func(t *testing.T) {
		res, err := c.Config.Update(ctx, func(cfg *openstreamer.ConfigDocument) error {
			return errors.Join(
				cfg.Set("sessions.idle_timeout_sec", 60),
				cfg.Set("server.log.level", "debug"),
				cfg.Set("templates[news]", openstreamer.Template{Outputs: &openstreamer.Outputs{HLS: true}}),
			)
		})
		if err != nil || res.ETag == "" {
			t.Fatalf("%+v, %v", res, err)
		}
		text, etag, err := c.Config.Get(ctx)
		if err != nil || etag != res.ETag || !strings.Contains(string(text), "level: debug # quiet") || strings.Contains(string(text), tokenSecret) {
			t.Errorf("%q, %v\n%s", etag, err, text)
		}
		if file, err := os.ReadFile(s.config); err != nil || !strings.Contains(string(file), tokenSecret) {
			t.Errorf("the update lost the token secret: %v", err)
		}
		if _, _, err := c.Config.Get(ctx, openstreamer.IfNoneMatch(etag)); !errors.Is(err, openstreamer.ErrNotModified) {
			t.Errorf("a config that did not change: %v", err)
		}
		if _, err := c.Config.Reload(ctx); err != nil {
			t.Error(err)
		}
		if st, err := c.Config.Status(ctx); err != nil || st.Stale || st.LoadedAt.IsZero() {
			t.Errorf("%+v, %v", st, err)
		}
	})

	t.Run("updates at once", func(t *testing.T) {
		if _, err := c.Streams.Put(ctx, &openstreamer.Stream{Name: "shared", Disabled: true, Inputs: []openstreamer.Input{{URL: "rtsp://127.0.0.1:1/0"}}}); err != nil {
			t.Fatal(err)
		}
		// Every caller adds one entry, so a lost update is a missing entry.
		const streamCallers, configCallers = 7, 20
		var wg sync.WaitGroup
		for i := range streamCallers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := c.Streams.Update(ctx, "shared", func(st *openstreamer.Stream) error {
					st.Inputs = append(st.Inputs, openstreamer.Input{URL: fmt.Sprintf("rtsp://127.0.0.1:1/%d", i+1)})
					return nil
				}); err != nil {
					t.Errorf("stream caller %d: %v", i, err)
				}
			}()
		}
		for i := range configCallers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := c.Config.Update(ctx, func(cfg *openstreamer.ConfigDocument) error {
					return cfg.Set(fmt.Sprintf("templates[t%d]", i), openstreamer.Template{})
				}); err != nil {
					t.Errorf("config caller %d: %v", i, err)
				}
			}()
		}
		wg.Wait()
		if st, _, err := c.Streams.Get(ctx, "shared"); err != nil || len(st.Inputs) != 1+streamCallers {
			t.Errorf("%+v, %v", st, err)
		}
		text, _, err := c.Config.Get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for i := range configCallers {
			if !strings.Contains(string(text), fmt.Sprintf("name: t%d\n", i)) {
				t.Errorf("the template of caller %d is lost", i)
			}
		}
	})

	t.Run("files", func(t *testing.T) {
		ts := bytes.Repeat(append([]byte{0x47}, make([]byte, 187)...), 10)
		up, err := c.VOD.Put(ctx, "library", "phim/tập 1.ts", bytes.NewReader(ts), openstreamer.IfAbsent())
		if err != nil || !up.Created || up.Size != int64(len(ts)) {
			t.Fatalf("%+v, %v", up, err)
		}
		if _, err := c.VOD.Put(ctx, "library", "phim/tập 1.ts", bytes.NewReader(ts), openstreamer.IfAbsent()); !openstreamer.HasCode(err, openstreamer.CodePreconditionFailed) {
			t.Errorf("a second upload: %v", err)
		}
		// A reader of unknown length.
		again, err := c.VOD.Put(ctx, "library", "phim/tập 1.ts", io.MultiReader(bytes.NewReader(ts)), openstreamer.IfMatch(up.ETag))
		if err != nil || again.Created {
			t.Errorf("%+v, %v", again, err)
		}
		list, err := c.VOD.List(ctx, "library", "phim")
		if err != nil || len(list.Entries) != 1 || list.Entries[0].Path != "phim/tập 1.ts" {
			t.Errorf("%+v, %v", list, err)
		}
		d, err := c.VOD.Get(ctx, "library", "phim/tập 1.ts", openstreamer.ByteRange(188, 1))
		if err != nil {
			t.Fatal(err)
		}
		if b, err := io.ReadAll(d); err != nil || !bytes.Equal(b, []byte{0x47}) || d.Size != 1 {
			t.Errorf("read %x of %d, %v", b, d.Size, err)
		}
		d.Close()
		if err := c.VOD.Delete(ctx, "library", "phim/tập 1.ts"); err != nil {
			t.Error(err)
		}
		if mounts, err := c.VOD.Mounts(ctx); err != nil || len(mounts) != 1 || !mounts[0].Available {
			t.Errorf("%+v, %v", mounts, err)
		}
		if assets, err := c.Assets.List(ctx); err != nil || len(assets) != 0 {
			t.Errorf("%+v, %v", assets, err)
		}
		if _, err := c.Assets.Put(ctx, "a.png", strings.NewReader("no picture")); !openstreamer.HasCode(err, openstreamer.CodeInvalidAsset) {
			t.Errorf("a bad picture: %v", err)
		}
	})

	t.Run("sessions", func(t *testing.T) {
		if list, err := c.Sessions.List(ctx, &openstreamer.SessionFilter{Stream: "cam1", Limit: 10}); err != nil || list.Total != len(list.Sessions) {
			t.Errorf("%+v, %v", list, err)
		}
		if err := c.Sessions.Kick(ctx, strings.Repeat("0", 32)); !openstreamer.IsNotFound(err) {
			t.Errorf("a missing session: %v", err)
		}
	})

	t.Run("webhook", func(t *testing.T) {
		if _, err := c.Webhooks.Test(ctx, "hook"); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the test event", func() bool { return hooked.has(openstreamer.EventWebhookTest, "") })
		eventually(t, "the stream's event", func() bool { return hooked.has(openstreamer.EventStreamCreated, "cam1") })
		if st, err := c.Webhooks.Status(ctx); err != nil || st.Targets[0].Failures != 0 || st.Events.Published == 0 {
			t.Errorf("%+v, %v", st, err)
		}
	})

	t.Run("other reads", func(t *testing.T) {
		if m, err := c.System.Metrics(ctx); err != nil || !bytes.Contains(m, []byte("openstreamer_")) {
			t.Errorf("%d bytes, %v", len(m), err)
		}
		if d, err := c.System.OpenAPI(ctx); err != nil || !bytes.Contains(d, []byte("openapi")) {
			t.Errorf("%d bytes, %v", len(d), err)
		}
	})

	t.Run("events over a restart", func(t *testing.T) {
		eventually(t, "the feed's event", func() bool { return fed.has(openstreamer.EventStreamCreated, "cam1") })
		s.stop()
		s.start(t) //nolint:contextcheck // the server outlives the test's context
		eventually(t, "the reset", func() bool { return fed.has(openstreamer.EventReset, "") })
		if err := c.Streams.Delete(ctx, "cam1"); err != nil {
			t.Fatal(err)
		}
		eventually(t, "an event of the new server", func() bool { return fed.has(openstreamer.EventStreamDeleted, "cam1") })
		stopFeed()
		if err := <-feedDone; !errors.Is(err, context.Canceled) {
			t.Errorf("the feed ended with %v", err)
		}
	})
}
