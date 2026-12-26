package openstreamer

import (
	"bytes"
	"context"
	"net/http"
	"time"
)

// ConfigService reads and changes the server's config, one YAML text.
type ConfigService interface {
	// Get returns the config's YAML text, its secrets masked, and its tag for [ConfigService.Put]. Only an
	// editor may read it. It takes [IfNoneMatch].
	Get(ctx context.Context, opts ...ReadOption) (yaml []byte, etag string, err error)

	// Put replaces the whole config and applies it. etag is the tag that Get returned with the text that yaml
	// was made from: the server refuses a write without one. A secret left as [Mask] keeps the stored one.
	Put(ctx context.Context, yaml []byte, etag string) (*ApplyResult, error)

	// Update changes a part of the config: it reads the text, has edit change it, and writes it back only if
	// nobody else wrote in between. When someone did, it starts again from the new text, so edit may run more
	// than once. An error of edit ends it with nothing written, and is returned as it is. Any edit of a stream
	// or a policy changes the text too. Callers at once fare as in [StreamsService.Update].
	//
	//	_, err := c.Config.Update(ctx, func(cfg *openstreamer.ConfigDocument) error {
	//		return cfg.Set("sessions.idle_timeout_sec", 60)
	//	})
	//
	// The server judges and applies the whole config, and touches only what differs. For a stream or a policy
	// alone, [StreamsService.Update] and [PoliciesService.Update] do the same with a typed document.
	Update(ctx context.Context, edit func(*ConfigDocument) error) (*ApplyResult, error)

	// Reload reads the config file from the server's disk and applies it.
	Reload(ctx context.Context) (*ApplyResult, error)

	// Status returns the state of the config.
	Status(ctx context.Context) (*ConfigStatus, error)
}

type configService struct{ c *core }

const configPath = "/api/v1/config"

func (s *configService) Get(ctx context.Context, opts ...ReadOption) (yaml []byte, etag string, err error) {
	b, h, err := s.c.getBytes(ctx, configPath, opts)
	if err != nil {
		return nil, "", err
	}
	return b, etagOf(h), nil
}

// ApplyResult is what a write of the config or a reload did.
type ApplyResult struct {
	Streams         []Outcome `json:"streams"`          // one per stream of the old and the new config, by name
	RestartRequired []string  `json:"restart_required"` // the keys that take effect only when the server starts again
	ETag            string    `json:"etag"`             // the config's new tag
}

// Outcome is what an edit did to one stream.
type Outcome struct {
	Name    string  `json:"name"`
	Applied Applied `json:"applied"`
}

func (s *configService) Put(ctx context.Context, yaml []byte, etag string) (*ApplyResult, error) {
	var out ApplyResult
	_, err := s.c.do(ctx, call{
		method: http.MethodPut, path: configPath, body: bytes.NewReader(yaml),
		contentType: "application/yaml", options: IfMatch(etag).set,
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *configService) Update(ctx context.Context, edit func(*ConfigDocument) error) (*ApplyResult, error) {
	return update(ctx, func() (func() (*ApplyResult, error), error) {
		text, etag, err := s.Get(ctx)
		if err != nil {
			return nil, err
		}
		doc, err := ParseConfig(text)
		if err != nil {
			return nil, err
		}
		if err := edit(doc); err != nil {
			return nil, err
		}
		if text, err = doc.Text(); err != nil {
			return nil, err
		}
		return func() (*ApplyResult, error) { return s.Put(ctx, text, etag) }, nil
	})
}

func (s *configService) Reload(ctx context.Context) (*ApplyResult, error) {
	var out ApplyResult
	if _, err := s.c.do(ctx, call{method: http.MethodPost, path: "/api/v1/reload"}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ConfigStatus is the state of the config in force and of its file.
type ConfigStatus struct {
	ETag            string      `json:"etag"`
	LoadedAt        time.Time   `json:"loaded_at"`
	Stale           bool        `json:"stale"`       // the file differs, and every write is refused until a reload
	LoadErrors      []string    `json:"load_errors"` // what the start left out, and the streams that cannot run
	LastReloadAt    time.Time   `json:"last_reload_at"`
	LastReloadError string      `json:"last_reload_error,omitempty"`
	RestartRequired []string    `json:"restart_required"`
	Certificate     *CertStatus `json:"certificate,omitempty"` // nil without TLS
}

// CertStatus is the TLS certificate in force.
type CertStatus struct {
	NotAfter  time.Time `json:"not_after"`
	Names     []string  `json:"names"`
	LoadedAt  time.Time `json:"loaded_at"`
	LastError string    `json:"last_error,omitempty"` // why the latest read of the files failed
}

func (s *configService) Status(ctx context.Context) (*ConfigStatus, error) {
	var out ConfigStatus
	if _, err := s.c.get(ctx, "/api/v1/config/status", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
