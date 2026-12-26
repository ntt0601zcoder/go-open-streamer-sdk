# Contributing

```sh
go test -race ./...
golangci-lint run
```

`TestIntegration` runs against a real server, and is skipped without one:

```sh
scripts/fetch-server.sh v2.0.3 /tmp/openstreamer   # prints the binary's path; linux/amd64
OPENSTREAMER_BIN=<that path> go test -race -run TestIntegration .
```

## Make the SDK cover a new server release

`testdata/openapi.json` and `testdata/events.md` are copies of the server's files at `ServerVersion`. The tests of
`contract_test.go` compare them with the Go types, the codes, the events and the methods, so a new copy fails them
wherever the SDK lags.

1. Run `scripts/sync-contract.sh v2.x.y`, and make the tests pass again.
2. Say in the documentation of each new field and method which server it needs.
3. Set `ServerVersion` in `version.go`, and add the release to the matrix in `.github/workflows/ci.yml`.
4. Update both tables of `README.md`, and `CHANGELOG.md`. `TestVersionsDocumented` checks the versions.

A server release leaves *Works with* only when the SDK stops working with it, which raises `MinServerVersion`.

## Decisions

- The types are written by hand, not generated: the ETags, the event feed, the uploads and the fields where an absent
  value and a zero one differ would need as much code around a generator.
- `Put` refuses a document that was read with unknown fields. Dropping a rule that a policy has, because the SDK is
  old, would open the stream to those it kept out.
- An empty tag in `IfMatch` is an error, so that a lost tag never becomes an unconditional write.
- Only reads are sent again after a 503.
- No error, log or formatted client holds a credential.
