package openstreamer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// StreamsService reads and changes the streams.
type StreamsService interface {
	// List returns every stream.
	List(ctx context.Context) (*StreamList, error)

	// Get returns a stream of the config as written, and its tag for [IfMatch]. What the stream leaves to its
	// template is absent: [StreamsService.Resolved] fills it in.
	Get(ctx context.Context, name string) (st *Stream, etag string, err error)

	// Resolved returns what a stream runs, a runtime stream too: its document, with what it leaves out filled
	// in from its template.
	Resolved(ctx context.Context, name string) (*Stream, error)

	// Put creates the stream st.Name, or replaces its whole document, and applies it at once. With [IfMatch]
	// it replaces only the document that was read.
	//
	// A document with a field that this SDK does not know is refused with [ErrUnknownFields]. A server older
	// than a field that st sets refuses it with [CodeBadRequest].
	Put(ctx context.Context, st *Stream, opts ...WriteOption) (*PutStreamResult, error)

	// Update changes a part of a stream: it reads the document, has edit change it, and writes it back only if
	// nobody else wrote in between. When someone did, it starts again from the new document, so edit may run
	// more than once. An error of edit ends it with nothing written, and is returned as it is. Callers that
	// update at once therefore keep each other's changes, and the last one wins where they change the same
	// field. One that loses 15 times in a row gets the server's refusal, with [CodePreconditionFailed].
	//
	//	_, err := c.Streams.Update(ctx, "cam1", func(st *openstreamer.Stream) error {
	//		st.Title = "Front gate"
	//		return nil
	//	})
	Update(ctx context.Context, name string, edit func(*Stream) error) (*PutStreamResult, error)

	// Delete removes a stream from the config. A runtime stream is in no config: end its publisher's session
	// instead. It takes [IfMatch].
	Delete(ctx context.Context, name string, opts ...WriteOption) error

	// Status returns the state of a stream, a runtime stream too.
	Status(ctx context.Context, name string) (*Status, error)

	// Statuses returns the state of every stream, by name.
	Statuses(ctx context.Context) ([]Status, error)

	// Restart builds a running stream again from the same config, and returns its status, which may still be
	// the old one's: it does not wait for the stream to be up. It needs Open Streamer v2.0.1.
	Restart(ctx context.Context, name string) (*Status, error)

	// ActivateInput switches a stream to the input of this index, from 0, and pins it there until it fails. It
	// does not wait for the switch, which the event [EventInputSwitched] reports. It needs Open Streamer v2.0.1.
	ActivateInput(ctx context.Context, name string, index int) (*Activation, error)

	// DVR returns a stream's recording and its timeline. opts may be nil.
	DVR(ctx context.Context, name string, opts *DVROptions) (*DVRInfo, error)

	// Thumbnail returns the latest preview of a stream, a JPEG. It takes [IfNoneMatch].
	Thumbnail(ctx context.Context, name string, opts ...ReadOption) (*Download, error)

	// MintToken has the server sign a token of the stream. The package token of this module signs the same
	// token without the server.
	MintToken(ctx context.Context, name string, req TokenRequest) (*Token, error)
}

type streamsService struct{ c *core }

const streamsPath = "/api/v1/streams"

func streamPath(name, rest string) (string, error) {
	seg, err := segment("stream name", name)
	return streamsPath + "/" + seg + rest, err
}

// Applied is what an edit did to a stream.
type Applied string

// The effects of an edit.
const (
	AppliedCreated   Applied = "created"
	AppliedStarted   Applied = "started"
	AppliedStopped   Applied = "stopped"
	AppliedUnchanged Applied = "unchanged"
	AppliedMetadata  Applied = "metadata" // only the title, the description or the tags; nothing that runs was touched
	AppliedOutputs   Applied = "outputs"  // the outputs, in place
	AppliedLive      Applied = "live"     // the running stream, in place; no session ended
	AppliedRebuild   Applied = "rebuild"  // the stream was built again
	AppliedDeleted   Applied = "deleted"
)

// StreamList is every stream.
type StreamList struct {
	Streams []Stream        `json:"streams"` // the config's, as written, by name
	Runtime []RuntimeStream `json:"runtime"` // the ones a publish made from a template, by name
}

func (s *streamsService) List(ctx context.Context) (*StreamList, error) {
	var out StreamList
	if _, err := s.c.get(ctx, streamsPath, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *streamsService) Get(ctx context.Context, name string) (st *Stream, etag string, err error) {
	path, err := streamPath(name, "")
	if err != nil {
		return nil, "", err
	}
	st = new(Stream)
	resp, err := s.c.get(ctx, path, nil, st)
	if err != nil {
		return nil, "", err
	}
	return st, etagOf(resp.header), nil
}

func (s *streamsService) Resolved(ctx context.Context, name string) (*Stream, error) {
	return getStream[Stream](ctx, s.c, name, "/resolved", nil)
}

func getStream[T any](ctx context.Context, c *core, name, rest string, query url.Values) (*T, error) {
	path, err := streamPath(name, rest)
	if err != nil {
		return nil, err
	}
	out := new(T)
	if _, err := c.get(ctx, path, query, out); err != nil {
		return nil, err
	}
	return out, nil
}

// PutStreamResult is the answer to a stream's Put.
type PutStreamResult struct {
	Stream  Stream  `json:"stream"` // as stored, its secrets masked
	Applied Applied `json:"applied"`
	ETag    string  `json:"-"` // the stream's new tag
}

func (s *streamsService) Put(ctx context.Context, st *Stream, opts ...WriteOption) (*PutStreamResult, error) {
	if st == nil {
		return nil, errors.New("openstreamer: Streams.Put: the stream is nil")
	}
	if st.unknown {
		return nil, ErrUnknownFields
	}
	path, err := streamPath(st.Name, "")
	if err != nil {
		return nil, err
	}
	var out PutStreamResult
	resp, err := s.c.putJSON(ctx, path, st, &out, opts)
	if err != nil {
		return nil, err
	}
	out.ETag = etagOf(resp.header)
	return &out, nil
}

func (s *streamsService) Update(ctx context.Context, name string, edit func(*Stream) error) (*PutStreamResult, error) {
	return update(ctx, func() (func() (*PutStreamResult, error), error) {
		st, etag, err := s.Get(ctx, name)
		if err != nil {
			return nil, err
		}
		if err := edit(st); err != nil {
			return nil, err
		}
		if st.Name != name {
			return nil, errors.New("openstreamer: Streams.Update: the edit changed the name, which is the stream's key")
		}
		return func() (*PutStreamResult, error) { return s.Put(ctx, st, IfMatch(etag)) }, nil
	})
}

func (s *streamsService) Delete(ctx context.Context, name string, opts ...WriteOption) error {
	path, err := streamPath(name, "")
	if err != nil {
		return err
	}
	return s.c.delete(ctx, path, opts)
}

func (s *streamsService) Status(ctx context.Context, name string) (*Status, error) {
	return getStream[Status](ctx, s.c, name, "/status", nil)
}

func (s *streamsService) Statuses(ctx context.Context) ([]Status, error) {
	var out struct {
		Streams []Status `json:"streams"`
	}
	if _, err := s.c.get(ctx, "/api/v1/status", nil, &out); err != nil {
		return nil, err
	}
	return out.Streams, nil
}

func (s *streamsService) Restart(ctx context.Context, name string) (*Status, error) {
	return postStream[Status](ctx, s.c, name, "/restart", nil)
}

func postStream[T any](ctx context.Context, c *core, name, rest string, in any) (*T, error) {
	path, err := streamPath(name, rest)
	if err != nil {
		return nil, err
	}
	req := call{method: http.MethodPost, path: path}
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, fmt.Errorf("openstreamer: POST %s: encode the request: %w", path, err)
		}
		req.body, req.contentType = bytes.NewReader(b), "application/json"
	}
	out := new(T)
	if _, err := c.do(ctx, req, out); err != nil {
		return nil, err
	}
	return out, nil
}

// The states of an [Activation].
const (
	ActivationActive    = "active"    // the input was active already
	ActivationSwitching = "switching" // the switch waits for the input's next key frame
)

// Activation is the answer to a manual switch.
type Activation struct {
	Stream      string `json:"stream"`
	Input       int    `json:"input"`
	State       string `json:"state"`
	PinnedInput int    `json:"pinned_input"` // -1 for none
}

func (s *streamsService) ActivateInput(ctx context.Context, name string, index int) (*Activation, error) {
	return postStream[Activation](ctx, s.c, name, "/inputs/"+strconv.Itoa(index)+"/activate", nil)
}

// DVROptions limit what [StreamsService.DVR] returns.
type DVROptions struct {
	From, To time.Time // the window, to the second; zero is the recording's own start or end
	Limit    int       // the most ranges, up to 5000; 0 is 1000
}

func (s *streamsService) DVR(ctx context.Context, name string, opts *DVROptions) (*DVRInfo, error) {
	q := url.Values{}
	if opts != nil {
		if !opts.From.IsZero() {
			q.Set("from", strconv.FormatInt(opts.From.Unix(), 10))
		}
		if !opts.To.IsZero() {
			q.Set("to", strconv.FormatInt(opts.To.Unix(), 10))
		}
		if opts.Limit != 0 {
			q.Set("limit", strconv.Itoa(opts.Limit))
		}
	}
	return getStream[DVRInfo](ctx, s.c, name, "/dvr", q)
}

func (s *streamsService) Thumbnail(ctx context.Context, name string, opts ...ReadOption) (*Download, error) {
	path, err := streamPath(name, "/thumbnail.jpg")
	if err != nil {
		return nil, err
	}
	return s.c.download(ctx, path, setAll(opts))
}

// TokenAction is what a token allows.
type TokenAction string

// The actions of a token.
const (
	ActionPlay    TokenAction = "play"
	ActionPublish TokenAction = "publish"
)

// TokenRequest says which token to mint.
type TokenRequest struct {
	Action TokenAction `json:"action,omitempty"`  // "" is ActionPlay; only an editor mints one to publish
	TTLSec int         `json:"ttl_sec,omitempty"` // 0 is one hour, or the server's maximum when that is less
	ID     string      `json:"id,omitempty"`      // a label its sessions show: 1 to 64 of A-Z a-z 0-9 _ -
}

// Token is a play or a publish token: a player or a publisher sends it as token= in the query of its
// address. Do not log it.
type Token struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Format keeps the token out of a message that prints t.
func (t Token) Format(f fmt.State, _ rune) {
	fmt.Fprintf(f, "{Token:%s ExpiresAt:%s}", Mask, t.ExpiresAt)
}

func (s *streamsService) MintToken(ctx context.Context, name string, req TokenRequest) (*Token, error) {
	return postStream[Token](ctx, s.c, name, "/token", req)
}
