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

## Release

A merge of `main` into `release` releases the `Version` of `version.go`:

1. On `main`, set `Version` in `version.go`, and write its section `## v0.x.y` at the top of `CHANGELOG.md`. For a new
   minor version, add its row to the first table of `README.md`.
2. Open a pull request from `main` into `release`. The check *release check* says whether the version can be released.
3. Merge it with **Create a merge commit**. After a squash or a rebase the workflow releases nothing. Set `release`
   back to its last released commit then, and open a new pull request.

Protect the branch `release` with a ruleset that requires a pull request and *release check*, and allows only merge
commits, so that GitHub itself refuses the rest.

`.github/workflows/release.yml` then runs the whole CI on the merge commit, makes the tag and the GitHub release with
the section of `CHANGELOG.md` as its notes, and installs the release from the Go module proxy. When a job fails
before the tag is made, nothing is released: run it again, or merge a fix.

A released version never changes, because the module proxy keeps it for ever. Fix a bad release with the next one, and
mark the bad one with a `retract` line in `go.mod`. Commit nothing on `release` itself.

## Decisions

- The types are written by hand, not generated: the ETags, the event feed, the uploads and the fields where an absent
  value and a zero one differ would need as much code around a generator.
- `Put` refuses a document that was read with unknown fields. Dropping a rule that a policy has, because the SDK is
  old, would open the stream to those it kept out.
- An empty tag in `IfMatch` is an error, so that a lost tag never becomes an unconditional write.
- Only reads are sent again after a 503.
- Each kind of call has its own option type, because the server ignores a condition that a route does not have: an
  `IfAbsent` that a stream's `Put` took would replace the stream.
- A redirect to another scheme, host or port is an error, because the credentials would go along.
- No error, log or formatted client holds a credential.
