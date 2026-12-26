package openstreamer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Role is what a user may do.
type Role string

// The roles.
const (
	RoleViewer Role = "viewer" // reads
	RoleEditor Role = "editor" // reads and writes
	RoleToken  Role = "token"  // only mints play tokens
)

// Me is the user of the client's credentials, the server's version and its media ports.
type Me struct {
	Name      string    `json:"name"`
	Role      Role      `json:"role"`
	Streams   []string  `json:"streams"` // the streams the user may mint tokens for; nil is no limit
	Version   string    `json:"version"`
	Endpoints Endpoints `json:"endpoints"`
}

// Endpoints are the ports and the apps of the media listeners. A port that is 0 is a listener that is off.
type Endpoints struct {
	HTTP    int    `json:"http,omitempty"`
	HTTPS   int    `json:"https,omitempty"`
	RTMP    int    `json:"rtmp,omitempty"`
	RTMPS   int    `json:"rtmps,omitempty"`
	RTMPApp string `json:"rtmp_app,omitempty"`
	RTSP    int    `json:"rtsp,omitempty"`
	RTSPS   int    `json:"rtsps,omitempty"`
	RTSPApp string `json:"rtsp_app,omitempty"`
	SRT     int    `json:"srt,omitempty"`
	SRTApp  string `json:"srt_app,omitempty"`
}

// SignedIn is a sign-in. Do not log its token.
type SignedIn struct {
	Token     string    `json:"token"` // for [WithSignInToken]
	ExpiresAt time.Time `json:"expires_at"`
	IdleSec   int       `json:"idle_sec"` // the sign-in ends after so long without a request
	Me        Me        `json:"me"`
}

// Format keeps the token out of a message that prints s.
func (s SignedIn) Format(f fmt.State, _ rune) {
	fmt.Fprintf(f, "{Token:%s ExpiresAt:%s IdleSec:%d Me:%+v}", Mask, s.ExpiresAt, s.IdleSec, s.Me)
}

// SystemService reads the server's version, its metrics and the client's user, and signs in.
type SystemService interface {
	// Health asks whether the server answers. It needs no credentials.
	Health(ctx context.Context) error

	// Version returns the server's version, such as v2.0.3.
	Version(ctx context.Context) (string, error)

	// Me returns the user of the client's credentials.
	Me(ctx context.Context) (*Me, error)

	// SignIn opens a sign-in with the client's name and password. It does not change the client: give the
	// token to a new one, with [WithSignInToken]. A restart of the server ends every sign-in. It needs Open
	// Streamer v2.0.2.
	SignIn(ctx context.Context) (*SignedIn, error)

	// SignOut ends the sign-in whose token the client sends. It needs Open Streamer v2.0.2.
	SignOut(ctx context.Context) error

	// Metrics returns the server's metrics, in the Prometheus text format.
	Metrics(ctx context.Context) ([]byte, error)

	// OpenAPI returns the server's own OpenAPI document.
	OpenAPI(ctx context.Context) (json.RawMessage, error)
}

type systemService struct{ c *core }

func (s *systemService) Health(ctx context.Context) error {
	_, err := s.c.get(ctx, "/healthz", nil, nil)
	return err
}

func (s *systemService) Version(ctx context.Context) (string, error) {
	var out struct {
		Version string `json:"version"`
	}
	_, err := s.c.get(ctx, "/api/v1/version", nil, &out)
	return out.Version, err
}

func (s *systemService) Me(ctx context.Context) (*Me, error) {
	var out Me
	if _, err := s.c.get(ctx, "/api/v1/me", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *systemService) SignIn(ctx context.Context) (*SignedIn, error) {
	var out SignedIn
	if _, err := s.c.do(ctx, call{method: http.MethodPost, path: "/api/v1/login"}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *systemService) SignOut(ctx context.Context) error {
	_, err := s.c.do(ctx, call{method: http.MethodPost, path: "/api/v1/logout"}, nil)
	return err
}

func (s *systemService) Metrics(ctx context.Context) ([]byte, error) {
	b, _, err := s.c.getBytes(ctx, "/metrics", nil)
	return b, err
}

func (s *systemService) OpenAPI(ctx context.Context) (json.RawMessage, error) {
	b, _, err := s.c.getBytes(ctx, "/api/v1/openapi.json", nil)
	return b, err
}
