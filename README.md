# apprise-go-api

A stateless, hardened HTTP API for sending notifications, built on a Go port of
[Apprise](https://github.com/caronc/apprise), Chris Caron's notification
library. Send one message to Slack, Discord, Telegram, ntfy, email, webhooks
and 200+ other services from a single static binary, with no Python runtime.

The Go port is [unraid/apprise-go](https://github.com/unraid/apprise-go), which
this repository is forked from and follows. Upstream ports each Apprise release
(it matches **Apprise 2.4.0**) and checks it with its parity harness, which
replays the same notifications through Python Apprise and the Go port and
compares every request. On top of upstream, this repository:

- **adds the HTTP API** ([cmd/apprise-go-api](cmd/apprise-go-api/README.md));
- **carries a few provider fixes** upstream does not have yet, each with parity
  cases against Apprise 2.4.0. [PORTS.md](PORTS.md) lists them and the fork's
  history.

Not affiliated with or endorsed by the Apprise project or by upstream
apprise-go.

## The API

```bash
docker run --rm -p 8000:8000 -e APPRISE_TOKEN=change-me-to-16-chars+ \
  ghcr.io/core0-io/apprise-go-api:latest

curl -H "Authorization: Bearer change-me-to-16-chars+" localhost:8000/notify \
  -d '{"urls": ["ntfy://ntfy.sh/my-topic"], "title": "Disk almost full", "body": "93%"}'
```

- `POST /notify`: Apprise URLs and a message, each URL sent to and reported on
  separately. URLs are never stored or logged.
- `POST /webhook`: one pre-rendered JSON payload (Slack attachments, a Teams
  card) to one URL.
- Email as `mailtos://` URLs to `/notify`, through the egress filter too, with
  OAuth2 (`auth=oauth2`, SASL XOAUTH2) beside Apprise's own options.
- **Egress filter.** Every outgoing connection is checked against the resolved
  address, and private, loopback, link-local and metadata ranges are refused.
- **Scheme classes.** At build time, static analysis classifies each plugin as
  `http`, `socket`, `local` or `unknown`. Only plugins that send through the
  filtered HTTP client are enabled by default.
- **The image** is one static binary on Chainguard's `static` base, run as
  nonroot. It has no shell, no libc and no Python. CI scans it with Trivy and
  govulncheck, and each image carries an SBOM and provenance.

The [service README](cmd/apprise-go-api/README.md) covers the configuration
and security model.

## The library and CLI

The Go package and the `apprise` command (`cmd/apprise`) are upstream's, with
the fixes in [PORTS.md](PORTS.md):

```bash
go build -o apprise ./cmd/apprise
./apprise -t "Hello" -b "From apprise-go" "ntfy://ntfy.sh/my-topic"
./apprise --details        # every supported service
```

```go
import "github.com/unraid/apprise-go"
```

The module path is still `github.com/unraid/apprise-go`, so upstream merges
apply cleanly. This fork is consumed as a whole repository, not with
`go get`.

## Working on it

| | |
|---|---|
| [PORTS.md](PORTS.md) | What this fork carries on top of upstream, and its history |
| [PROCESS.md](PROCESS.md), [AGENTS.md](AGENTS.md) | Upstream's parity harness: environment, goldens, scripts |

```bash
go test ./...                              # parity tests skip without .venv
go generate ./cmd/apprise-go-api/...       # after changing a provider
docker build -t apprise-go-api:local .
```

To run the parity tests, clone `caronc/apprise` at the release in
`internal/version/version.go` (`UpstreamVersion`) beside this repository as
`../apprise`, then run `bash scripts/ci/setup_parity_env.sh` and
`bash scripts/ci/run_parity_tests.sh`.

`main` is upstream's `main` with our changes on top, each its own commit
with a conventional commit message. The fork's earlier history, when it
ported Apprise 2.4.0 itself (releases 2.4.0-1 and 2.4.0-2), is merged in
without its content, so its tags and changelog carry on.

**Keeping up.** A weekly workflow opens an issue when upstream apprise-go has
a newer release, to merge it into `main`, and another when Apprise does,
which waits for upstream to port it. Dependency upgrades arrive as a weekly
pull request.

**Releases** are named after the Apprise release they are built on, with our
own release number after it:

| Tag | Meaning |
|---|---|
| `2.4.0-1`, `2.4.0-2`, ... | our releases on Apprise 2.4.0 |
| `2.5.0-1` | the first on Apprise 2.5.0, once upstream ports it (the number starts again) |

`create-new-release` (run by hand) works out the next tag. It commits
CHANGELOG.md, creates a GitHub release and publishes the image as that tag,
moving `2.4.0` and `2.4` to it, so `apprise-go-api:2.4.0` is always our
newest release on Apprise 2.4.0. `main` publishes `latest`.
`update-changelog` keeps the Unreleased section current weekly. The
`v`-prefixed tags are upstream apprise-go's.

## Licence

BSD 2-Clause, as upstream: see [LICENSE](LICENSE) and [NOTICE.md](NOTICE.md).
The image carries both under `/usr/share/doc/apprise-go-api/`.
