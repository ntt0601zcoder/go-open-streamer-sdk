// Package webhook receives the events that Open Streamer sends to an HTTP target of its config's webhooks
// section.
//
//	h, err := webhook.NewHandler(func(ctx context.Context, events []openstreamer.Event) error {
//		for _, ev := range events {
//			log.Println(ev.Type, ev.Stream)
//		}
//		return nil
//	}, os.Getenv("HOOK_SECRET"))
//	if err != nil {
//		return err
//	}
//	http.Handle("POST /openstreamer", h)
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	openstreamer "github.com/ntt0601zcoder/open-streamer-go-sdk"
)

// The headers of a signed request.
const (
	HeaderTimestamp = "X-OpenStreamer-Timestamp"
	HeaderSignature = "X-OpenStreamer-Signature"
)

// Tolerance is how far a request's timestamp may be from this machine's clock.
const Tolerance = 5 * time.Minute

// MaxBody is the most bytes [NewHandler] takes of a request: far over a batch of the server's largest size,
// 1000 events, as they usually are.
const MaxBody = 16 << 20

const minSecret = 16 // the server's own minimum

// ErrSignature is the error of a request that is not signed, is signed with another secret, or is too old.
var ErrSignature = errors.New("webhook: the request has no valid signature of this time")

// HandleFunc takes the events of one request, 1 or more, in order.
//
// The server sends a request again when its answer is lost, and when this returns an error. So an event can
// come twice: drop one whose ID you have already taken. Return within the target's timeout_sec, 10 seconds
// by default.
type HandleFunc func(ctx context.Context, events []openstreamer.Event) error

// NewHandler returns a handler that checks each request's signature against the target's secret and gives
// its events to handle. With several secrets any one of them is good, which lets a target change its secret.
//
// It answers 204 once handle returns nil, and 500 when handle fails, which makes the server try again. A
// request without a valid signature gets 401 and never reaches handle. A signed body that is no list of
// events gets 400, and one over [MaxBody] gets 413: the server drops those events, for they would fail again.
func NewHandler(handle HandleFunc, secrets ...string) (http.Handler, error) {
	if handle == nil {
		return nil, errors.New("webhook: the handle func is nil")
	}
	if len(secrets) == 0 {
		return nil, errors.New("webhook: no secret: give the target one in the server's config")
	}
	for _, s := range secrets {
		if len(s) < minSecret {
			return nil, fmt.Errorf("webhook: a secret is shorter than %d bytes", minSecret)
		}
	}
	secrets = append([]string(nil), secrets...)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		now := time.Now()
		if _, err := parseSignature(r.Header, now); err != nil { // before a stranger's body is read
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
		if err != nil {
			status := http.StatusInternalServerError // a body cut short: the server tries again
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				status = http.StatusRequestEntityTooLarge
			}
			http.Error(w, http.StatusText(status), status)
			return
		}
		if err := Verify(r.Header, body, now, secrets...); err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		events, err := Decode(body)
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if err := handle(r.Context(), events); err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}), nil
}

// Verify checks a request's signature against the secrets. body is the request's body exactly as it came.
// Its error is [ErrSignature].
func Verify(h http.Header, body []byte, now time.Time, secrets ...string) error {
	sig, err := parseSignature(h, now)
	if err != nil {
		return err
	}
	for _, secret := range secrets {
		if secret == "" {
			continue // anyone can sign with it
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(h.Get(HeaderTimestamp) + "."))
		mac.Write(body)
		if hmac.Equal(sig, mac.Sum(nil)) {
			return nil
		}
	}
	return ErrSignature
}

// parseSignature returns the signature of a request whose timestamp is of this time.
func parseSignature(h http.Header, now time.Time) ([]byte, error) {
	sec, err := strconv.ParseInt(h.Get(HeaderTimestamp), 10, 64)
	if err != nil {
		return nil, ErrSignature
	}
	if at := time.Unix(sec, 0); at.Before(now.Add(-Tolerance)) || at.After(now.Add(Tolerance)) {
		return nil, ErrSignature
	}
	text, ok := strings.CutPrefix(h.Get(HeaderSignature), "sha256=")
	if !ok {
		return nil, ErrSignature
	}
	sig, err := hex.DecodeString(text)
	if err != nil || len(sig) != sha256.Size {
		return nil, ErrSignature
	}
	return sig, nil
}

// Decode reads the events of a request's body. It checks no signature: use it for a target without a
// secret, or after [Verify].
func Decode(body []byte) ([]openstreamer.Event, error) {
	var events []openstreamer.Event
	if err := json.Unmarshal(body, &events); err != nil {
		return nil, fmt.Errorf("webhook: decode the events: %w", err)
	}
	return events, nil
}
