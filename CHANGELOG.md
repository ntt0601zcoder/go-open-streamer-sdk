# Changelog

Every release names the Open Streamer release it is made for, and the ones it is tested with. The first section is
that of `Version` in `version.go`, and becomes the notes of its GitHub release.

## v0.1.1

Made for Open Streamer v2.0.3. Works with v2.0.0 to v2.0.3.

- The module is now `github.com/ntt0601zcoder/open-streamer-go-sdk`. Change the import paths: the package is still
  `openstreamer`, and nothing else changes. No new version comes out under the old path,
  `github.com/ntt0601zcoder/go-open-streamer-sdk`.

## v0.1.0

Made for Open Streamer v2.0.3. Works with v2.0.0 to v2.0.3.

- The whole REST API, each part behind an interface.
- `Streams.Update`, `Policies.Update` and `Config.Update`, which change a part of a document.
- The live event feed, with reconnection and resumption.
- The package `token`, which signs and verifies play and publish tokens.
- The package `webhook`, which receives webhooks and checks their signature.
