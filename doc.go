// Package openstreamer is the Go client of the REST API of Open Streamer v2, a live media server.
//
//	c, err := openstreamer.New("https://media.example.net:8443", openstreamer.WithBasicAuth(user, password))
//	if err != nil {
//		return err
//	}
//	st, etag, err := c.Streams.Get(ctx, "cam1")
//	if err != nil {
//		return err
//	}
//	st.Title = "Front gate"
//	_, err = c.Streams.Put(ctx, st, openstreamer.IfMatch(etag))
//
// A refused request returns an [*Error], with the status, the code and the list of problems the server
// answered. [HasCode] and [IsNotFound] test for one.
//
// # Secrets
//
// The server never shows a stored secret: a document it answers holds [Mask] in its place. A document
// written back with the mask keeps the stored secret, so a Get, an edit and a Put work as they are.
//
// # Versions
//
// [ServerVersion] is the server release this version of the SDK covers whole, and [MinServerVersion] the
// oldest one it works with. A server older than a method's route makes the method fail with an error that
// matches [ErrNoRoute]. A document with a field this SDK does not know is refused by Put with
// [ErrUnknownFields], since writing it back would drop the field.
//
// The package token signs and verifies play and publish tokens without the server, and the package
// webhook receives the server's webhooks.
package openstreamer
