package openstreamer

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// The options of a call have a type for each kind of call, so that one that the server would ignore there
// does not compile.
type (
	// WriteOption is an option of a write or a delete: [IfMatch].
	WriteOption interface {
		UploadOption
		write()
	}

	// UploadOption is an option of a file's upload: [IfMatch] or [IfAbsent].
	UploadOption interface {
		callOption
		upload()
	}

	// ReadOption is an option of a read: [IfNoneMatch].
	ReadOption interface {
		DownloadOption
		read()
	}

	// DownloadOption is an option of a file's download: [IfNoneMatch] or [ByteRange].
	DownloadOption interface {
		callOption
		download()
	}
)

type callOption interface {
	set(h http.Header) error
}

type (
	ifMatch     string
	ifAbsent    struct{}
	ifNoneMatch string
	byteRange   struct{ offset, length int64 }
)

func (ifMatch) write()        {}
func (ifMatch) upload()       {}
func (ifAbsent) upload()      {}
func (ifNoneMatch) read()     {}
func (ifNoneMatch) download() {}
func (byteRange) download()   {}

// setAll returns what sets the headers of opts.
func setAll[T callOption](opts []T) func(http.Header) error {
	return func(h http.Header) error {
		for _, opt := range opts {
			if err := opt.set(h); err != nil {
				return err
			}
		}
		return nil
	}
}

// IfMatch makes a write happen only if the document still has this tag, as a Get or a Put returned it.
// Otherwise the write fails with [CodePreconditionFailed] and changes nothing. The tag [AnyETag] matches
// any document that exists. Every tag of a stream, a policy and the config changes when the server restarts.
//
// An empty tag is an error, never an unconditional write.
func IfMatch(etag string) WriteOption { return ifMatch(etag) }

func (tag ifMatch) set(h http.Header) error {
	if tag == "" {
		return errors.New("openstreamer: IfMatch: the tag is empty")
	}
	h.Set("If-Match", string(tag))
	return nil
}

// AnyETag is the tag for [IfMatch] that any document that exists has.
const AnyETag = "*"

// IfAbsent makes an upload of an asset or a VOD file happen only if the file does not exist. Otherwise it
// fails with [CodePreconditionFailed]. The server has no such condition for a stream or a policy.
func IfAbsent() UploadOption { return ifAbsent{} }

func (ifAbsent) set(h http.Header) error {
	h.Set("If-None-Match", "*")
	return nil
}

// IfNoneMatch makes a read return [ErrNotModified] when the document still has this tag.
func IfNoneMatch(etag string) ReadOption { return ifNoneMatch(etag) }

func (tag ifNoneMatch) set(h http.Header) error {
	if tag == "" {
		return errors.New("openstreamer: IfNoneMatch: the tag is empty")
	}
	h.Set("If-None-Match", string(tag))
	return nil
}

// ByteRange makes a download return length bytes from offset, or everything from offset when length is
// negative.
func ByteRange(offset, length int64) DownloadOption { return byteRange{offset, length} }

func (r byteRange) set(h http.Header) error {
	if r.offset < 0 || r.length == 0 {
		return fmt.Errorf("openstreamer: ByteRange: no bytes at offset %d with length %d", r.offset, r.length)
	}
	end := ""
	if r.length > 0 {
		end = strconv.FormatInt(r.offset+r.length-1, 10)
	}
	h.Set("Range", "bytes="+strconv.FormatInt(r.offset, 10)+"-"+end)
	return nil
}

// etagOf returns an answer's tag as the server made it. A proxy that compresses the answer marks the tag as
// weak, and the server would never match that one.
func etagOf(h http.Header) string { return strings.TrimPrefix(h.Get("ETag"), "W/") }
