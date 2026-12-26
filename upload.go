package openstreamer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
)

// upload puts a file's bytes, and reports whether the file is new.
func (c *core) upload(ctx context.Context, path string, r io.Reader, out any, opts []UploadOption) (created bool, err error) {
	if r == nil {
		return false, errors.New("openstreamer: PUT " + path + ": the reader is nil")
	}
	body := newUploadBody(ctx, r)
	defer body.finish()
	resp, err := c.do(ctx, call{
		method: http.MethodPut, path: path, body: body, size: sizeOf(r),
		contentType: "application/octet-stream", options: setAll(opts),
	}, out)
	return err == nil && resp.status == http.StatusCreated, err
}

// sizeOf returns how many bytes r holds, or 0 when it cannot tell.
func sizeOf(r io.Reader) int64 {
	switch r := r.(type) {
	case *bytes.Buffer:
		return int64(r.Len())
	case *bytes.Reader:
		return int64(r.Len())
	case *strings.Reader:
		return int64(r.Len())
	}
	return 0
}

// uploadBody is the caller's reader for as long as the upload runs. net/http may go on reading a body after
// it has returned the answer, and would then take bytes from the caller's next use of the reader. And it
// waits for a Read before it gives up a request, which a pipe without a writer would never end.
type uploadBody struct {
	ctx     context.Context //nolint:containedctx // of this upload alone
	r       io.Reader
	buf     []byte        // what r reads into: a Read that is given up must not write to net/http's own
	reading chan struct{} // holds a value during a Read of r
	over    atomic.Bool
}

func newUploadBody(ctx context.Context, r io.Reader) *uploadBody {
	return &uploadBody{ctx: ctx, r: r, buf: make([]byte, 32<<10), reading: make(chan struct{}, 1)}
}

func (b *uploadBody) Read(p []byte) (int, error) {
	select {
	case b.reading <- struct{}{}:
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	}
	if b.over.Load() {
		<-b.reading
		return 0, errors.New("openstreamer: the upload is over")
	}
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	buf := b.buf[:min(len(p), len(b.buf))]
	go func() {
		n, err := b.r.Read(buf)
		<-b.reading
		done <- result{n, err}
	}()
	select {
	case res := <-done:
		return copy(p, buf[:res.n]), res.err
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	}
}

// finish lets no other Read reach r, and waits for one that has, unless ctx ends.
func (b *uploadBody) finish() {
	b.over.Store(true)
	select {
	case b.reading <- struct{}{}:
		<-b.reading
	case <-b.ctx.Done():
	}
}
