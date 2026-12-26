package openstreamer

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// CallOption changes one request.
type CallOption func(http.Header) error

// IfMatch makes a write happen only if the document still has this tag, as a Get or a Put returned it.
// Otherwise the write fails with [CodePreconditionFailed] and changes nothing. The tag [AnyETag] matches
// any document that exists. Every tag of a stream, a policy and the config changes when the server restarts.
//
// An empty tag is an error, never an unconditional write.
func IfMatch(etag string) CallOption {
	return func(h http.Header) error {
		if etag == "" {
			return errors.New("openstreamer: IfMatch: the tag is empty")
		}
		h.Set("If-Match", etag)
		return nil
	}
}

// AnyETag is the tag for [IfMatch] that any document that exists has.
const AnyETag = "*"

// IfAbsent makes an upload of an asset or a VOD file happen only if the file does not exist. Otherwise it
// fails with [CodePreconditionFailed].
func IfAbsent() CallOption {
	return func(h http.Header) error {
		h.Set("If-None-Match", "*")
		return nil
	}
}

// IfNoneMatch makes a read return [ErrNotModified] when the document still has this tag. It is for the
// reads of the config, a thumbnail, an asset and a VOD file.
func IfNoneMatch(etag string) CallOption {
	return func(h http.Header) error {
		if etag == "" {
			return errors.New("openstreamer: IfNoneMatch: the tag is empty")
		}
		h.Set("If-None-Match", etag)
		return nil
	}
}

// ByteRange makes a read of an asset or a VOD file return length bytes from offset, or everything from
// offset when length is negative.
func ByteRange(offset, length int64) CallOption {
	return func(h http.Header) error {
		if offset < 0 || length == 0 {
			return fmt.Errorf("openstreamer: ByteRange: no bytes at offset %d with length %d", offset, length)
		}
		end := ""
		if length > 0 {
			end = strconv.FormatInt(offset+length-1, 10)
		}
		h.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-"+end)
		return nil
	}
}
