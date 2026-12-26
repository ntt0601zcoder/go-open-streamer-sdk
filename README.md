# go-open-streamer-sdk

The Go client of [Open Streamer](https://github.com/ntt0601zcoder/open-streamer) v2: its whole REST API, its live
event feed, its play and publish tokens, and its webhooks.

```sh
go get github.com/ntt0601zcoder/go-open-streamer-sdk
```

It needs Go 1.23 or later. Its one dependency is `go.yaml.in/yaml/v3`, which edits the config.

## Which version for which server

| SDK | Made for | Works with | Go |
|---|---|---|---|
| v0.1.x | Open Streamer **v2.0.3** | v2.0.0 to v2.0.3 | 1.23+ |

*Made for* is the release whose whole API the SDK covers. *Works with* are the releases that the SDK's tests run
against, each a real server. Open Streamer v1 has another API, and no version of this SDK works with it.

An SDK on a server older than the one it is made for lacks what that server lacks:

| It needs | What |
|---|---|
| v2.0.1 | `Policies`, `Streams.Restart`, `Streams.ActivateInput`, `token.SignPolicy` |
| v2.0.1 | The stream's `Title`, `Description`, `Tags`, `Live` and `PlaybackPolicy`, and the fields marked so in their documentation |
| v2.0.2 | `System.SignIn`, `System.SignOut` and `WithSignInToken` |

- A method that the server has no route for returns an error that matches `ErrNoRoute`.
- A write with a field that the server does not know is refused by the server, with `CodeBadRequest`.

On a server newer than the SDK, everything the SDK knows goes on working. A document that holds a field the SDK does
not know is read, but `Put`, `Update` and `ConfigDocument.Set` refuse to write it back with `ErrUnknownFields`, because
that would drop the field. Upgrade the SDK then.

The constants `openstreamer.ServerVersion` and `openstreamer.MinServerVersion` hold the same versions.
[CHANGELOG.md](CHANGELOG.md) names the server of every release.

## Use it

```go
c, err := openstreamer.New("https://media.example.net:8444", openstreamer.WithBasicAuth(user, password))
if err != nil {
	return err
}

res, err := c.Streams.Put(ctx, &openstreamer.Stream{
	Name:    "cam1",
	Inputs:  []openstreamer.Input{{URL: "rtsp://camera.example.net/stream1"}},
	Outputs: &openstreamer.Outputs{HLS: true, DASH: true},
})
```

| Part | What it does |
|---|---|
| `c.Streams` | Lists, reads, writes, restarts and deletes streams, reads their status, recording and thumbnail, switches inputs, mints tokens |
| `c.Config` | Reads, edits, replaces and reloads the config |
| `c.Policies` | The playback policies |
| `c.Sessions` | Lists and kicks viewers and publishers |
| `c.Events` | The live event feed |
| `c.Assets`, `c.VOD` | Uploads, downloads, lists and deletes watermark files and VOD files |
| `c.Webhooks` | The state and the test of the webhook targets |
| `c.System` | Health, version, the user, sign-in, metrics |

### Update a part

The API has no partial update: a `PUT` replaces the whole document, and drops what it leaves out. `Update` reads the
document, changes it and writes it back, only if nobody else wrote in between. If someone did, it starts again.

So two callers that update at once both succeed. If they change different fields, both changes stay; if they change
the same field, the last one wins. A plain `Put` without `IfMatch` has no such check: it replaces what is there.

```go
_, err := c.Streams.Update(ctx, "cam1", func(st *openstreamer.Stream) error {
	st.Title = "Front gate"
	return nil
})
```

`c.Policies.Update` does the same for a policy, and `c.Config.Update` for any key of the config. The comments of the
file and all the rest stay:

```go
_, err := c.Config.Update(ctx, func(cfg *openstreamer.ConfigDocument) error {
	return errors.Join(
		cfg.Set("sessions.idle_timeout_sec", 60),
		cfg.Set("users[grafana].role", "viewer"),
		cfg.Set("templates[news].outputs", openstreamer.Outputs{HLS: true}),
	)
})
```

The server shows a stored secret as `xxxxx`, and keeps it when `xxxxx` comes back, so an update never loses one.

### Errors

```go
var refused *openstreamer.Error
switch {
case openstreamer.IsNotFound(err):
case openstreamer.HasCode(err, openstreamer.CodePreconditionFailed): // someone else wrote first
case errors.As(err, &refused):
	log.Println(refused.StatusCode, refused.Code, refused.Errors)
}
```

A read is sent again after a 503, twice at most (`WithRetries`). A write is never sent again.

### Events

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

The loop connects again by itself, and resumes after the last event.

### Tokens and webhooks

```go
text, err := token.Sign(secret, token.Claims{
	Action: token.Play, Stream: "cam1", Expires: token.ExpiresAfter(time.Now(), 4*time.Hour),
})

h, err := webhook.NewHandler(func(ctx context.Context, events []openstreamer.Event) error {
	return save(ctx, events) // an error makes the server send them again
}, hookSecret)
```

### Replace or wrap a part

Every part of the client is an interface. Embed it to change one method, or put a fake in its place in a test:

```go
type auditedStreams struct{ openstreamer.StreamsService }

func (a auditedStreams) Delete(ctx context.Context, name string, opts ...openstreamer.WriteOption) error {
	log.Println("delete", name)
	return a.StreamsService.Delete(ctx, name, opts...)
}

c.Streams = auditedStreams{c.Streams}
```

The parts are independent: a wrapped `Delete` or `Put` is not what another method, such as `Update`, calls inside.
`WithHTTPClient` takes a client with a transport of your own, which sees every request.

## License

[MIT](LICENSE)
