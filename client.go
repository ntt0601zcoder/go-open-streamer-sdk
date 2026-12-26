package openstreamer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Mask is what the server shows in place of a stored secret. A write that sends it back where the server
// showed it keeps the stored secret.
const Mask = "xxxxx"

const (
	clientName = "open-streamer-go-sdk"

	defaultRetries    = 2
	retryBase         = 500 * time.Millisecond
	maxRetryWait      = 30 * time.Second
	headerTimeout     = 2 * time.Minute // an upload may wait 30 s for its slot, and an edit applies before it answers
	eventIdle         = 45 * time.Second
	eventReconnectMin = time.Second
	eventReconnectMax = 30 * time.Second
)

// Client calls one server. It is safe for concurrent use. Make one with [New].
//
// Every part is an interface, so that a program can replace it, or wrap it and change one method:
//
//	type auditedStreams struct{ openstreamer.StreamsService }
//
//	func (a auditedStreams) Delete(ctx context.Context, name string, opts ...openstreamer.WriteOption) error {
//		log.Println("delete", name)
//		return a.StreamsService.Delete(ctx, name, opts...)
//	}
//
//	c.Streams = auditedStreams{c.Streams}
//
// Replace a part before the client is shared between goroutines. A test can make a Client of its own fakes
// alone. Embed the interface in such a type, as above: a later version of the SDK may add methods to it.
type Client struct {
	System   SystemService
	Streams  StreamsService
	Events   EventsService
	Config   ConfigService
	Sessions SessionsService
	Policies PoliciesService
	Assets   AssetsService
	VOD      VODService
	Webhooks WebhooksService
}

// core sends the requests of every service.
type core struct {
	base      string // scheme, host and path, without a slash at the end
	http      *http.Client
	auth      func(*http.Request) // a func, so that printing a client prints no credential
	userAgent string
	retries   int
	retryBase time.Duration
}

// Option configures a [Client].
type Option func(*core) error

// WithBasicAuth sends the name and password of a user of the server's config with every request. The
// credentials cross the network in clear over http. No request follows a redirect to another scheme, host or
// port, so they reach the server of the base URL alone.
func WithBasicAuth(user, password string) Option {
	return func(c *core) error {
		if user == "" {
			return errors.New("openstreamer: WithBasicAuth: the user is empty")
		}
		c.auth = func(r *http.Request) { r.SetBasicAuth(user, password) }
		return nil
	}
}

// WithSignInToken sends the token of a sign-in, as [SystemService.SignIn] returns it, with every request. It is
// not a play or a publish token. It needs Open Streamer v2.0.2.
func WithSignInToken(token string) Option {
	return func(c *core) error {
		if token == "" {
			return errors.New("openstreamer: WithSignInToken: the token is empty")
		}
		c.auth = func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
		return nil
	}
}

// WithHTTPClient sends the requests through h, for a private CA or a proxy. h is copied, not changed. Its
// Timeout also bounds every download and every connection of the event feed, so leave it 0 and give each
// call a context with a deadline.
func WithHTTPClient(h *http.Client) Option {
	return func(c *core) error {
		if h == nil {
			return errors.New("openstreamer: WithHTTPClient: the client is nil")
		}
		cp := *h
		c.http = &cp
		return nil
	}
}

// WithUserAgent replaces the User-Agent header.
func WithUserAgent(ua string) Option {
	return func(c *core) error {
		c.userAgent = ua
		return nil
	}
}

// WithRetries sets how often a read is sent again after a 503 answer: 2 times by default, 0 for never. A
// write is never sent again.
func WithRetries(n int) Option {
	return func(c *core) error {
		if n < 0 {
			return errors.New("openstreamer: WithRetries: the number is negative")
		}
		c.retries = n
		return nil
	}
}

// New returns a client of the server whose API is at baseURL, such as http://127.0.0.1:8081. A path in
// baseURL is kept, for a reverse proxy that serves the API under one. New makes no request.
func New(baseURL string, opts ...Option) (*Client, error) {
	// The errors never quote baseURL, which may hold a password.
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, errors.New("openstreamer: the base URL cannot be parsed")
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https", u.Host == "":
		return nil, errors.New("openstreamer: the base URL is not http://host:port or https://host:port")
	case u.User != nil:
		return nil, errors.New("openstreamer: the base URL holds credentials: use WithBasicAuth")
	case u.RawQuery != "", u.Fragment != "":
		return nil, errors.New("openstreamer: the base URL holds a query or a fragment")
	}
	c := &core{
		base:      u.Scheme + "://" + u.Host + strings.TrimRight(u.EscapedPath(), "/"),
		http:      &http.Client{Transport: defaultTransport()},
		auth:      func(*http.Request) {},
		userAgent: clientName + "/" + strings.TrimPrefix(Version, "v"),
		retries:   defaultRetries,
		retryBase: retryBase,
	}
	for _, opt := range opts {
		if err := opt(c); err != nil {
			return nil, err
		}
	}
	// net/http turns a redirected PUT or DELETE into a GET, which would look like a write that worked, and it
	// sends the credentials along to another port and from https to http.
	follow := c.http.CheckRedirect
	c.http.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if via[0].Method != http.MethodGet {
			return http.ErrUseLastResponse
		}
		if origin(req.URL) != origin(via[0].URL) {
			return errors.New("the redirect leaves the server of the base URL, and the credentials stay with it")
		}
		if follow != nil {
			return follow(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &Client{
		System:  &systemService{c},
		Streams: &streamsService{c},
		Events: &eventsService{
			c: c, answer: headerTimeout, idle: eventIdle, reconnectMin: eventReconnectMin, reconnectMax: eventReconnectMax,
		},
		Config:   &configService{c},
		Sessions: &sessionsService{c},
		Policies: &policiesService{c},
		Assets:   &assetsService{c},
		VOD:      &vodService{c},
		Webhooks: &webhooksService{c},
	}, nil
}

func origin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return u.Scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

func defaultTransport() http.RoundTripper {
	t, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}
	t = t.Clone()
	t.ResponseHeaderTimeout = headerTimeout
	return t
}

// call is one request. path is escaped.
type call struct {
	method, path string
	query        url.Values
	body         io.Reader
	size         int64 // of the body, when net/http cannot tell; 0 is not known
	contentType  string
	options      func(http.Header) error // nil for none
}

// send sends the request and returns a 2xx answer, whose body the caller closes. Any other answer is an
// error. A GET is sent again after a 503.
func (c *core) send(ctx context.Context, in call) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		resp, err := c.sendOnce(ctx, in)
		var e *Error
		if err == nil || in.method != http.MethodGet || attempt >= c.retries ||
			!errors.As(err, &e) || e.StatusCode != http.StatusServiceUnavailable {
			return resp, err
		}
		wait := e.RetryAfter
		if wait == 0 {
			wait = c.retryBase << min(attempt, 10)
		}
		if wait > maxRetryWait || sleep(ctx, wait) != nil {
			return nil, err
		}
	}
}

func (c *core) sendOnce(ctx context.Context, in call) (*http.Response, error) {
	target := c.base + in.path
	if len(in.query) > 0 {
		target += "?" + in.query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, in.method, target, in.body)
	if err != nil {
		return nil, fmt.Errorf("openstreamer: %s %s: %w", in.method, in.path, err)
	}
	if in.size > 0 {
		req.ContentLength = in.size
	}
	if in.options != nil {
		if err := in.options(req.Header); err != nil {
			return nil, err
		}
	}
	if in.contentType != "" {
		req.Header.Set("Content-Type", in.contentType)
	}
	if in.method != http.MethodGet {
		req.Header.Set("X-Requested-By", clientName)
	}
	req.Header.Set("User-Agent", c.userAgent)
	c.auth(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openstreamer: %w", err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return resp, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return nil, ErrNotModified
	}
	return nil, responseError(in.method, in.path, resp)
}

// reply is what a method needs of an answer besides its body.
type reply struct {
	status int
	header http.Header
}

// do sends the request and decodes the answer's JSON into out, unless out is nil.
func (c *core) do(ctx context.Context, in call, out any) (reply, error) {
	resp, err := c.send(ctx, in)
	if err != nil {
		return reply{}, err
	}
	defer resp.Body.Close()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return reply{}, fmt.Errorf("openstreamer: %s %s: decode the answer: %w", in.method, in.path, err)
		}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // so that the connection is used again
	return reply{resp.StatusCode, resp.Header}, nil
}

func (c *core) get(ctx context.Context, path string, query url.Values, out any) (reply, error) {
	return c.do(ctx, call{method: http.MethodGet, path: path, query: query}, out)
}

// getBytes reads a whole answer that is no JSON document of this package.
func (c *core) getBytes(ctx context.Context, path string, opts []ReadOption) ([]byte, http.Header, error) {
	resp, err := c.send(ctx, call{method: http.MethodGet, path: path, options: setAll(opts)})
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("openstreamer: GET %s: %w", path, err)
	}
	return b, resp.Header, nil
}

// putJSON writes a document.
func (c *core) putJSON(ctx context.Context, path string, in, out any, opts []WriteOption) (reply, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return reply{}, fmt.Errorf("openstreamer: PUT %s: encode the document: %w", path, err)
	}
	return c.do(ctx, call{
		method: http.MethodPut, path: path, body: bytes.NewReader(b), contentType: "application/json", options: setAll(opts),
	}, out)
}

// An Update that loses to another write starts again, at most so many times in all. Between two attempts it
// waits a random time, up to a limit that doubles from the first to the last, so that many callers at once
// all get their turn.
const (
	updateAttempts  = 15
	updateFirstWait = 10 * time.Millisecond
	updateLastWait  = 500 * time.Millisecond
)

// update runs prepare, which reads and edits, and then the write that it returns, until the write does not
// lose to another one.
func update[T any](ctx context.Context, prepare func() (write func() (*T, error), err error)) (*T, error) {
	limit := updateFirstWait
	for attempt := 1; ; attempt++ {
		write, err := prepare()
		if err != nil {
			return nil, err
		}
		out, err := write()
		if attempt == updateAttempts || !HasCode(err, CodePreconditionFailed) {
			return out, err
		}
		if err := sleep(ctx, rand.N(limit)); err != nil {
			return nil, fmt.Errorf("openstreamer: wait to update again: %w", err)
		}
		limit = min(2*limit, updateLastWait)
	}
}

func (c *core) delete(ctx context.Context, path string, opts []WriteOption) error {
	_, err := c.do(ctx, call{method: http.MethodDelete, path: path, options: setAll(opts)}, nil)
	return err
}

// Download is a file being read from the server. Close it when done.
type Download struct {
	io.ReadCloser
	ContentType string
	ETag        string
	Size        int64 // the bytes this download holds; -1 when the server does not say
}

func (c *core) download(ctx context.Context, path string, options func(http.Header) error) (*Download, error) {
	resp, err := c.send(ctx, call{method: http.MethodGet, path: path, options: options}) //nolint:bodyclose // the caller closes the Download
	if err != nil {
		return nil, err
	}
	return &Download{
		ReadCloser:  resp.Body,
		ContentType: resp.Header.Get("Content-Type"),
		ETag:        etagOf(resp.Header),
		Size:        resp.ContentLength,
	}, nil
}

// segment escapes one segment of a path. A segment that is empty or made of dots would name another
// route once the path is cleaned.
func segment(what, s string) (string, error) {
	if s == "" || s == "." || s == ".." {
		return "", fmt.Errorf("openstreamer: %q is no %s", s, what)
	}
	return url.PathEscape(s), nil
}

// filePath escapes a path of several segments.
func filePath(p string) (string, error) {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		esc, err := segment("segment of a file path", part)
		if err != nil {
			return "", err
		}
		parts[i] = esc
	}
	return strings.Join(parts, "/"), nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// hasUnknownFields reports whether b, which decodes into v's type, holds a field v has no place for.
func hasUnknownFields(b []byte, v any) bool {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v) != nil
}
