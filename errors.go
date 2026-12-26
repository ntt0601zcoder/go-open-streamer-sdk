package openstreamer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ErrorCode is the machine-readable code of an [Error].
type ErrorCode string

// The codes the server answers.
const (
	CodeBadRequest           ErrorCode = "bad_request"
	CodeUnauthorized         ErrorCode = "unauthorized"
	CodeForbidden            ErrorCode = "forbidden"
	CodeNotFound             ErrorCode = "not_found"
	CodeNotRunning           ErrorCode = "not_running"
	CodeConflict             ErrorCode = "conflict"
	CodeConfigChanged        ErrorCode = "config_changed"
	CodeConfigUnreadable     ErrorCode = "config_unreadable"
	CodePreconditionFailed   ErrorCode = "precondition_failed"
	CodeTooLarge             ErrorCode = "too_large"
	CodeUnsupportedMediaType ErrorCode = "unsupported_media_type"
	CodeInvalidConfig        ErrorCode = "invalid_config"
	CodeInvalidSpec          ErrorCode = "invalid_spec"
	CodePreconditionRequired ErrorCode = "precondition_required"
	CodeTooManyAttempts      ErrorCode = "too_many_attempts"
	CodeConfigWriteFailed    ErrorCode = "config_write_failed"
	CodeInternal             ErrorCode = "internal"
	CodeUnavailable          ErrorCode = "unavailable"
	CodeInvalidAsset         ErrorCode = "invalid_asset"
	CodeAssetsFull           ErrorCode = "assets_full"
	CodeAssetsOff            ErrorCode = "assets_off"
	CodeAssetInUse           ErrorCode = "asset_in_use"
	CodePolicyInUse          ErrorCode = "policy_in_use"
	CodeAssetWriteFailed     ErrorCode = "asset_write_failed"
	CodeProbeFailed          ErrorCode = "probe_failed"
	CodeConfigInvalidEntries ErrorCode = "config_invalid_entries"
	CodeVODFileInUse         ErrorCode = "vod_file_in_use"
	CodeInvalidVODFile       ErrorCode = "invalid_vod_file"
	CodeVODFull              ErrorCode = "vod_full"
	CodeVODWriteFailed       ErrorCode = "vod_write_failed"
	CodeRuntimeStream        ErrorCode = "runtime_stream"
	CodeNoTokenSecret        ErrorCode = "no_token_secret"
)

var (
	// ErrNotModified is returned by a read with [IfNoneMatch] when the document still has that tag.
	ErrNotModified = errors.New("openstreamer: not modified")
	// ErrNoRoute is matched by the error of a call that the server has no route for: the server is older
	// than the route, or the base URL is not the server's API.
	ErrNoRoute = errors.New("no such route: the server may be older than this method needs, or the base URL may be wrong")
	// ErrUnknownFields is returned by a Put, or a [ConfigDocument.Set], of a document that was read with a field this SDK does not
	// know. The write would have dropped that field: use an SDK version made for the server's version.
	ErrUnknownFields = errors.New("openstreamer: the document was read with fields this SDK version does not know, and writing it would drop them")
)

// Error is a request that the server refused. Branch on the code, never on the message.
type Error struct {
	StatusCode int           // the HTTP status
	Code       ErrorCode     // "" when the answer was not the API's error document
	Message    string        // a sentence for a person
	Errors     []string      // every single problem, for the codes that have several
	RetryAfter time.Duration // how long the server asks to wait; 0 when it does not say
	Method     string        // of the request
	Path       string        // of the request, without the base URL and the query

	noRoute bool
}

// Error returns the request, the status, the code and every problem.
func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "openstreamer: %s %s: %d", e.Method, e.Path, e.StatusCode)
	if e.Code != "" {
		b.WriteString(" " + string(e.Code))
	}
	if e.Message != "" {
		b.WriteString(": " + e.Message)
	}
	if len(e.Errors) > 0 {
		b.WriteString(": " + strings.Join(e.Errors, "; "))
	}
	return b.String()
}

// Is makes errors.Is(err, ErrNoRoute) report a call the server has no route for.
func (e *Error) Is(target error) bool { return target == ErrNoRoute && e.noRoute }

// HasCode reports whether err is an [*Error] with one of the codes.
func HasCode(err error, codes ...ErrorCode) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	for _, c := range codes {
		if e.Code == c {
			return true
		}
	}
	return false
}

// IsNotFound reports whether err says that the stream, the policy, the session or the file named does not
// exist. It is false for a route the server does not have, which is [ErrNoRoute].
func IsNotFound(err error) bool { return HasCode(err, CodeNotFound) }

// maxErrorBody bounds what is read of an error's body.
const maxErrorBody = 1 << 20

// responseError reads a refused request's answer.
func responseError(method, path string, resp *http.Response) error {
	e := &Error{StatusCode: resp.StatusCode, Method: method, Path: path, RetryAfter: retryAfter(resp.Header, time.Now())}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody)) // what was read is enough for an error
	var doc struct {
		Error struct {
			Code    ErrorCode `json:"code"`
			Message string    `json:"message"`
			Errors  []string  `json:"errors"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &doc) == nil && doc.Error.Code != "" {
		e.Code, e.Message, e.Errors = doc.Error.Code, doc.Error.Message, doc.Error.Errors
		return e
	}
	// Not the API's document: a path no route answers, or a proxy's page, which is not worth quoting.
	e.Message = http.StatusText(resp.StatusCode)
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		e.noRoute = true
		e.Message = ErrNoRoute.Error()
	}
	return e
}

// retryAfter reads a Retry-After header, in seconds or as a date; 0 without a usable one.
func retryAfter(h http.Header, now time.Time) time.Duration {
	v := h.Get("Retry-After")
	if v == "" {
		return 0
	}
	if sec, err := strconv.ParseInt(v, 10, 32); err == nil {
		return max(0, time.Duration(sec)*time.Second)
	}
	if at, err := http.ParseTime(v); err == nil {
		return max(0, at.Sub(now))
	}
	return 0
}
