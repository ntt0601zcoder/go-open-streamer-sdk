package token

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var secret = []byte("0123456789abcdef0123456789abcdef")

// The tokens were made with openssl, as the documentation of Open Streamer describes.
func TestKnownTokens(t *testing.T) {
	exp := time.Unix(1900000000, 0)
	for _, tc := range []struct {
		claims Claims
		want   string
	}{
		{Claims{Play, "cam1", exp, "viewer-7"}, "1900000000.viewer-7.0J-7oaE_U2hf4Ha0WIuhWTltWz-2rEoZs2B2k9wbWns"},
		{Claims{Publish, "cam1", exp, ""}, "1900000000.xD1ShLfnKpxlhI5UM0N3yue_9-WXmp7yDYdagKtEt-c"},
	} {
		got, err := Sign(secret, tc.claims)
		if err != nil || got != tc.want {
			t.Errorf("Sign(%+v) = %s, %v; want %s", tc.claims, got, err, tc.want)
		}
		c, err := Verify(secret, tc.claims.Action, "cam1", tc.want, exp.Add(-time.Second))
		if err != nil || c != tc.claims {
			t.Errorf("Verify(%s) = %+v, %v", tc.want, c, err)
		}
	}
	if got, err := SignPolicy(secret, "cam1", exp); err != nil || got != "1900000000.H33B7BBk6qjo_01R5UCrV4m9qV3rNEwXnpbrE2M_L58" {
		t.Errorf("SignPolicy = %s, %v", got, err)
	}
}

func TestVerifyRefuses(t *testing.T) {
	exp := time.Unix(1900000000, 0)
	now := exp.Add(-time.Minute)
	good, err := Sign(secret, Claims{Action: Play, Stream: "cam1", Expires: exp, ID: "v"})
	if err != nil {
		t.Fatal(err)
	}
	noID := strings.Replace(good, ".v.", ".", 1)
	for name, tc := range map[string]struct {
		secret []byte
		action Action
		stream string
		text   string
		now    time.Time
		want   error
	}{
		"expired":              {secret, Play, "cam1", good, exp, ErrExpired},
		"other action":         {secret, Publish, "cam1", good, now, ErrSignature},
		"other stream":         {secret, Play, "cam2", good, now, ErrSignature},
		"other secret":         {[]byte("another secret of 16+"), Play, "cam1", good, now, ErrSignature},
		"no secret":            {nil, Play, "cam1", good, now, ErrSignature},
		"ID taken out":         {secret, Play, "cam1", noID, now, ErrSignature},
		"later expiry":         {secret, Play, "cam1", "2" + good[1:], now, ErrSignature},
		"forged and expired":   {secret, Play, "cam2", good, exp, ErrSignature},
		"empty":                {secret, Play, "cam1", "", now, ErrMalformed},
		"line break at end":    {secret, Play, "cam1", good + "\n", now, ErrMalformed},
		"zero before":          {secret, Play, "cam1", "0" + good, now, ErrMalformed},
		"cut":                  {secret, Play, "cam1", good[:len(good)-1], now, ErrMalformed},
		"four parts":           {secret, Play, "cam1", "1." + good, now, ErrMalformed},
		"spare signature bits": {secret, Play, "cam1", good[:len(good)-1] + "_", now, ErrMalformed},
	} {
		if _, err := Verify(tc.secret, tc.action, tc.stream, tc.text, tc.now); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
}

func TestSignRefuses(t *testing.T) {
	ok := Claims{Action: Play, Stream: "cam1", Expires: time.Unix(1900000000, 0)}
	for name, change := range map[string]func(*Claims){
		"action": func(c *Claims) { c.Action = "" },
		"stream": func(c *Claims) { c.Stream = "a\nb" },
		"none":   func(c *Claims) { c.Stream = "" },
		"expiry": func(c *Claims) { c.Expires = time.Time{} },
		"id":     func(c *Claims) { c.ID = "a.b" },
	} {
		c := ok
		change(&c)
		if _, err := Sign(secret, c); err == nil {
			t.Errorf("%s: signed %+v", name, c)
		}
	}
	if _, err := Sign([]byte("short"), ok); err == nil {
		t.Error("signed with a short secret")
	}
	if _, err := SignPolicy([]byte("short"), "cam1", ok.Expires); err == nil {
		t.Error("signed a policy token with a short secret")
	}
}

func TestExpiresAfter(t *testing.T) {
	now := time.Unix(100, 1)
	if got := ExpiresAfter(now, time.Second); got.Unix() != 102 {
		t.Errorf("got %d", got.Unix())
	}
	if got := ExpiresAfter(time.Unix(100, 0), time.Second); got.Unix() != 101 {
		t.Errorf("got %d", got.Unix())
	}
}
