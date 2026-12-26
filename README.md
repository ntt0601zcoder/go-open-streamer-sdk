<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo-dark.svg">
  <img src="docs/logo-light.svg" alt="Open Streamer" width="284" height="64">
</picture>

# Go SDK for Open Streamer

[![Go Reference](https://pkg.go.dev/badge/github.com/ntt0601zcoder/go-open-streamer-sdk.svg)](https://pkg.go.dev/github.com/ntt0601zcoder/go-open-streamer-sdk)
[![CI](https://github.com/ntt0601zcoder/go-open-streamer-sdk/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/ntt0601zcoder/go-open-streamer-sdk/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

The Go client of [Open Streamer](https://github.com/ntt0601zcoder/open-streamer) v2: its REST API, live events, play and
publish tokens, and webhooks.

```sh
go get github.com/ntt0601zcoder/go-open-streamer-sdk
```

## Supported versions

| SDK | Made for | Works with | Go |
|---|---|---|---|
| v0.1.x | Open Streamer **v2.0.3** | v2.0.0 to v2.0.3 | 1.23+ |

Every release in *Works with* is tested with a real server. Open Streamer v1 is not supported.

Some parts need a newer server than v2.0.0:

| Needs | What |
|---|---|
| v2.0.1 | `Policies`, `Streams.Restart`, `Streams.ActivateInput`, `token.SignPolicy`, and the stream's `Title`, `Description`, `Tags`, `Live` and `PlaybackPolicy` |
| v2.0.2 | `System.SignIn`, `System.SignOut`, `WithSignInToken` |

The documentation of each other field says so too. On an older server, a missing method returns `ErrNoRoute`, and the
server refuses an unknown field with `CodeBadRequest`. On a newer server, a document with a field that the SDK does not
know can be read, but writing it back returns `ErrUnknownFields`, so that nothing is lost: upgrade the SDK.

## Quick start

```go
c, err := openstreamer.New("http://127.0.0.1:8081", openstreamer.WithBasicAuth(user, password))
if err != nil {
	return err
}

res, err := c.Streams.Put(ctx, &openstreamer.Stream{
	Name:    "cam1",
	Inputs:  []openstreamer.Input{{URL: "rtsp://camera.example.net/stream1"}},
	Outputs: &openstreamer.Outputs{HLS: true, DASH: true},
})
```

The client has the parts `Streams`, `Config`, `Policies`, `Sessions`, `Events`, `Assets`, `VOD`, `Webhooks` and
`System`. The [reference](https://pkg.go.dev/github.com/ntt0601zcoder/go-open-streamer-sdk) has every method, with
examples.

## Update a part

A `Put` replaces the whole document. `Update` changes a part of it, and keeps the changes that others make at the same
time:

```go
_, err := c.Streams.Update(ctx, "cam1", func(st *openstreamer.Stream) error {
	st.Title = "Front gate"
	return nil
})

_, err = c.Config.Update(ctx, func(cfg *openstreamer.ConfigDocument) error {
	return cfg.Set("sessions.idle_timeout_sec", 60)
})
```

The function runs again when someone else wrote first, so do nothing in it but the edit. Secrets read as `xxxxx`, and
the server keeps the stored one when `xxxxx` comes back.

## Errors

```go
var refused *openstreamer.Error
switch {
case openstreamer.IsNotFound(err):
case openstreamer.HasCode(err, openstreamer.CodeInvalidConfig):
case errors.As(err, &refused):
	log.Println(refused.StatusCode, refused.Code, refused.Errors)
}
```

## Events

The loop reconnects by itself, and resumes after the last event:

```go
for ev, err := range c.Events.Subscribe(ctx, "stream.*", "input.*") {
	if err != nil {
		return err
	}
	if ev.Type == openstreamer.EventReset {
		// Events may be missing: read again whatever you keep.
	}
}
```

## Tokens and webhooks

```go
text, err := token.Sign(secret, token.Claims{
	Action: token.Play, Stream: "cam1", Expires: token.ExpiresAfter(time.Now(), 4*time.Hour),
})

h, err := webhook.NewHandler(func(ctx context.Context, events []openstreamer.Event) error {
	return save(ctx, events) // an error makes the server send them again
}, hookSecret)
```

## Override a part

Every part is an interface. Embed it to change one method, or put a fake in its place in a test:

```go
type auditedStreams struct{ openstreamer.StreamsService }

func (a auditedStreams) Delete(ctx context.Context, name string, opts ...openstreamer.WriteOption) error {
	log.Println("delete", name)
	return a.StreamsService.Delete(ctx, name, opts...)
}

c.Streams = auditedStreams{c.Streams}
```

## More

- [CHANGELOG.md](CHANGELOG.md): the changes, and the server of every release.
- [CONTRIBUTING.md](CONTRIBUTING.md): tests, new server versions and releases.
