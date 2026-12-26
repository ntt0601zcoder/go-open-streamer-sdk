package openstreamer

import (
	"context"
	"net/url"
	"strconv"
	"time"
)

// SessionsService lists and ends the live sessions: the viewers' and the publishers'.
type SessionsService interface {
	// List returns the live sessions that filter selects. filter may be nil.
	List(ctx context.Context, filter *SessionFilter) (*SessionList, error)

	// Get returns a live session.
	Get(ctx context.Context, id string) (*Session, error)

	// Kick ends a session, and keeps its viewer or publisher out for 60 seconds.
	Kick(ctx context.Context, id string) error
}

type sessionsService struct{ c *core }

const sessionsPath = "/api/v1/sessions"

// Direction says whether a session plays or publishes.
type Direction string

// The directions.
const (
	DirectionPlay    Direction = "play"
	DirectionPublish Direction = "publish"
)

// Session is one live session.
type Session struct {
	ID             string    `json:"id"`
	Direction      Direction `json:"direction"`
	Stream         string    `json:"stream"`
	Served         string    `json:"served"` // the name asked for, such as a rendition's
	Output         Output    `json:"output"`
	Remote         string    `json:"remote"`            // ip:port, or the IP alone
	Country        string    `json:"country,omitempty"` // ISO 3166-1 alpha-2; needs sessions.geoip_db and v2.0.1
	Secure         bool      `json:"secure"`
	Transport      string    `json:"transport,omitempty"` // of RTSP: tcp or udp
	SRTP           bool      `json:"srtp,omitempty"`
	Inferred       bool      `json:"inferred,omitempty"`   // made out from requests; it ends when they stop
	Timeshift      bool      `json:"timeshift,omitempty"`  // it plays a recording
	Authorized     bool      `json:"authorized"`           // it came with a token that verified
	TokenKind      string    `json:"token_kind,omitempty"` // server or policy
	TokenID        string    `json:"token_id,omitempty"`
	TokenExpiresAt time.Time `json:"token_expires_at"` // zero without a token
	StartedAt      time.Time `json:"started_at"`
	LastSeenAt     time.Time `json:"last_seen_at"`
	Bytes          int64     `json:"bytes"`
}

// SessionList is the sessions that match.
type SessionList struct {
	Sessions []Session `json:"sessions"` // the first ones, oldest first
	Total    int       `json:"total"`    // how many match, beyond the limit too
}

// SessionFilter selects sessions. A zero field selects every one.
type SessionFilter struct {
	Stream    string
	Output    Output
	Direction Direction
	Limit     int // the most sessions, up to 10000; 0 is 1000
}

func (s *sessionsService) List(ctx context.Context, filter *SessionFilter) (*SessionList, error) {
	q := url.Values{}
	if filter != nil {
		for k, v := range map[string]string{
			"stream": filter.Stream, "output": string(filter.Output), "direction": string(filter.Direction),
		} {
			if v != "" {
				q.Set(k, v)
			}
		}
		if filter.Limit != 0 {
			q.Set("limit", strconv.Itoa(filter.Limit))
		}
	}
	var out SessionList
	if _, err := s.c.get(ctx, sessionsPath, q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *sessionsService) Get(ctx context.Context, id string) (*Session, error) {
	seg, err := segment("session ID", id)
	if err != nil {
		return nil, err
	}
	var out Session
	if _, err := s.c.get(ctx, sessionsPath+"/"+seg, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *sessionsService) Kick(ctx context.Context, id string) error {
	seg, err := segment("session ID", id)
	if err != nil {
		return err
	}
	return s.c.delete(ctx, sessionsPath+"/"+seg, nil)
}
