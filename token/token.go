// Package token signs and verifies the play and publish tokens of Open Streamer without a server: a
// backend that holds the config's sessions.token_secret hands them out itself.
//
//	text, err := token.Sign(secret, token.Claims{
//		Action:  token.Play,
//		Stream:  "cam1",
//		Expires: token.ExpiresAfter(time.Now(), 4*time.Hour),
//		ID:      "viewer-7",
//	})
//
// A player or a publisher sends the token as token= in the query of its address. A token names one stream,
// and plays the stream's renditions too. Whoever holds the secret can sign a token of any stream.
//
// [SignPolicy] signs the other kind of token, of a playback policy's own token_secret.
package token

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Action is what a token allows.
type Action string

// The actions. A token of one never allows the other.
const (
	Play    Action = "play"
	Publish Action = "publish"
)

// Claims are what a token says.
type Claims struct {
	Action  Action
	Stream  string    // the stream's own name, never a rendition's
	Expires time.Time // to the second
	ID      string    // a label that the token's sessions show: 1 to 64 of A-Z a-z 0-9 _ -, or "" for none
}

// The errors of Verify.
var (
	ErrMalformed = errors.New("token: malformed")
	ErrSignature = errors.New("token: wrong signature")
	ErrExpired   = errors.New("token: expired")
)

const (
	domain    = "openstreamer-token-v1\n"
	maxExpiry = 999999999999
)

var (
	idRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// form is <expiry>.<signature> or <expiry>.<id>.<signature>; the signature is 32 bytes in base64url.
	form = regexp.MustCompile(`^([1-9][0-9]{0,11})\.(?:([A-Za-z0-9_-]{1,64})\.)?([A-Za-z0-9_-]{43})$`)
	// b64 refuses a signature whose spare bits are set, so that one signature has one text.
	b64 = base64.RawURLEncoding.Strict()
)

// ExpiresAfter returns now + ttl, rounded up to the second, which is a token's precision.
func ExpiresAfter(now time.Time, ttl time.Duration) time.Time {
	at := now.Add(ttl)
	if at.Nanosecond() > 0 {
		return time.Unix(at.Unix()+1, 0)
	}
	return time.Unix(at.Unix(), 0)
}

// Sign returns the token of c, signed with the server's sessions.token_secret, which is 16 to 256 bytes.
func Sign(secret []byte, c Claims) (string, error) {
	switch {
	case c.Action != Play && c.Action != Publish:
		return "", errors.New("token: sign: the action is not play or publish")
	case c.ID != "" && !idRE.MatchString(c.ID):
		return "", errors.New("token: sign: the ID is not 1 to 64 of A-Z a-z 0-9 _ -")
	}
	if err := check(secret, c.Stream, c.Expires); err != nil {
		return "", err
	}
	exp := strconv.FormatInt(c.Expires.Unix(), 10)
	text := exp + "."
	if c.ID != "" {
		text += c.ID + "."
	}
	return text + b64.EncodeToString(serverMAC(secret, c.Action, c.Stream, exp, c.ID)), nil
}

// SignPolicy returns a play token of a stream, signed with the token_secret of the playback policy that
// the stream names. It opens a stream whose policy has require_token, and never one with outputs.play_auth,
// which takes a token of [Sign] alone. The server takes it until 60 seconds after expires. It needs Open
// Streamer v2.0.1.
func SignPolicy(policySecret []byte, stream string, expires time.Time) (string, error) {
	if err := check(policySecret, stream, expires); err != nil {
		return "", err
	}
	exp := strconv.FormatInt(expires.Unix(), 10)
	return exp + "." + b64.EncodeToString(sum(policySecret, stream+"|"+exp)), nil
}

// Verify checks text as a token of [Sign] for the action on the stream, and returns its claims. A token is
// valid until its expiry. The signature is checked first, so that a forged token is never ErrExpired.
func Verify(secret []byte, action Action, stream, text string, now time.Time) (Claims, error) {
	m := form.FindStringSubmatch(text)
	if m == nil {
		return Claims{}, ErrMalformed
	}
	exp, id := m[1], m[2]
	sig, err := b64.DecodeString(m[3])
	if err != nil {
		return Claims{}, ErrMalformed
	}
	unix, err := strconv.ParseInt(exp, 10, 64)
	if err != nil {
		return Claims{}, ErrMalformed
	}
	expires := time.Unix(unix, 0)
	if (action != Play && action != Publish) || check(secret, stream, expires) != nil ||
		!hmac.Equal(sig, serverMAC(secret, action, stream, exp, id)) {
		return Claims{}, ErrSignature
	}
	if !now.Before(expires) {
		return Claims{}, ErrExpired
	}
	return Claims{Action: action, Stream: stream, Expires: expires, ID: id}, nil
}

// check holds what the server would refuse. No error quotes the secret.
func check(secret []byte, stream string, expires time.Time) error {
	if len(secret) < 16 || len(secret) > 256 {
		return errors.New("token: sign: the secret is not 16 to 256 bytes")
	}
	if stream == "" || len(stream) > 255 || strings.ContainsFunc(stream, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return errors.New("token: sign: the stream is empty, too long or holds a control character")
	}
	if u := expires.Unix(); u < 1 || u > maxExpiry {
		return errors.New("token: sign: the expiry is out of range")
	}
	return nil
}

func serverMAC(secret []byte, action Action, stream, exp, id string) []byte {
	return sum(secret, domain+string(action)+"\n"+stream+"\n"+exp+"\n"+id)
}

func sum(secret []byte, msg string) []byte {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte(msg))
	return h.Sum(nil)
}
