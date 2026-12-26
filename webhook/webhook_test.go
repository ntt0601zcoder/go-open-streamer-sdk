package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	openstreamer "github.com/ntt0601zcoder/go-open-streamer-sdk"
)

const (
	secret = "0123456789abcdef"
	other  = "fedcba9876543210"
	body   = `[{"version":1,"id":"a-1","type":"stream.started","stream":"cam1","data":{}},{"id":"a-2","type":"server.stopping","data":{}}]`
)

func request(body, secret string, at time.Time) *http.Request {
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(body))
	stamp := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "." + body))
	r.Header.Set(HeaderTimestamp, stamp)
	r.Header.Set(HeaderSignature, "sha256="+hex.EncodeToString(mac.Sum(nil)))
	return r
}

func TestHandler(t *testing.T) {
	now := time.Now()
	unsigned := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(body))
	tampered := request(body, secret, now)
	tampered.Body = http.NoBody
	for name, tc := range map[string]struct {
		req    *http.Request
		fail   error
		status int
		events int
	}{
		"good":        {request(body, secret, now), nil, 204, 2},
		"old secret":  {request(body, other, now), nil, 204, 2},
		"wrong":       {request(body, "another secret 16", now), nil, 401, 0},
		"unsigned":    {unsigned, nil, 401, 0},
		"tampered":    {tampered, nil, 401, 0},
		"replayed":    {request(body, secret, now.Add(-Tolerance-time.Minute)), nil, 401, 0},
		"from later":  {request(body, secret, now.Add(Tolerance+time.Minute)), nil, 401, 0},
		"no events":   {request("{", secret, now), nil, 400, 0},
		"handle fail": {request(body, secret, now), errors.New("the database is down"), 500, 2},
		"get":         {httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil), nil, 405, 0},
	} {
		var got []openstreamer.Event
		h, err := NewHandler(func(_ context.Context, events []openstreamer.Event) error {
			got = events
			return tc.fail
		}, secret, other)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, tc.req)
		if w.Code != tc.status || len(got) != tc.events {
			t.Errorf("%s: %d with %d events, want %d with %d", name, w.Code, len(got), tc.status, tc.events)
		}
		if strings.Contains(w.Body.String(), "database") {
			t.Errorf("%s: the answer shows the error", name)
		}
	}
}

func TestTooLarge(t *testing.T) {
	h, err := NewHandler(func(context.Context, []openstreamer.Event) error { return nil }, secret)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request(strings.Repeat(" ", MaxBody+1), secret, time.Now()))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("got %d", w.Code)
	}
}

func TestNewHandlerRefuses(t *testing.T) {
	handle := func(context.Context, []openstreamer.Event) error { return nil }
	for name, err := range map[string]error{
		"no func":      errOf(NewHandler(nil, secret)),
		"no secret":    errOf(NewHandler(handle)),
		"empty secret": errOf(NewHandler(handle, secret, "")),
	} {
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	r := request(body, "", time.Now())
	if err := Verify(r.Header, []byte(body), time.Now(), ""); !errors.Is(err, ErrSignature) {
		t.Errorf("an empty secret verified: %v", err)
	}
}

func errOf(_ http.Handler, err error) error { return err }
