# apprise-go-api

A stateless HTTP API over this repository's apprise-go, the Go port of
[Apprise](https://github.com/caronc/apprise). POST Apprise URLs and a message
and it is delivered to each; it can also send email through one SMTP server
the operator configures, and post pre-rendered webhooks.

Image: `ghcr.io/core0-io/apprise-go-api` -- one static binary on
`cgr.dev/chainguard/static` (~19 MB, ~7 MB compressed). No shell, no libc, no
Python, nonroot.

## API

`POST /notify` (Bearer token)

```json
{
  "urls":   ["slack://T000/B000/XXXX/#alerts", "mailtos://…"],
  "title":  "Disk almost full",
  "body":   "wrk-2 at 93%",
  "type":   "warning",
  "format": "markdown"
}
```

`type` is `info` (default), `success`, `warning` or `failure`; `format` is
`text` (default), `markdown` or `html`. Unknown fields are refused --
including attachments, which apprise-go fetches by URL.

Every URL is validated before anything is sent; then each is sent in turn and
reported on its own:

```json
{"sent": 1, "failed": 1, "results": [
  {"scheme": "slack", "ok": true},
  {"scheme": "mailtos", "ok": false, "error": "smtp.example.com/…: auth failed"}
]}
```

200 when all were sent, 502 when any failed, 400 for a bad request (nothing
sent), 401 without the token. `GET /schemes` (Bearer) lists what is enabled;
`GET /health` needs no token.

URLs are never stored or logged, and errors are redacted to scheme and host:
receiver secrets stay with the caller.

`POST /webhook` (Bearer) -- one filtered POST of a payload the caller has
already rendered (Slack attachments, a Teams MessageCard), for receivers whose
format title-and-body would flatten:

```json
{"url": "https://hooks.slack.com/services/…", "body": {"attachments": […]}, "user_agent": "example/1.2.3"}
```

`body` is JSON, or a string holding JSON. One attempt; redirects are not
followed. 200 delivered, 422 a 4xx retrying cannot fix, 502 retryable (5xx,
408, 429, refused address, no answer), so the caller owns retry policy.

### Email through the operator's SMTP server

`POST /email` (Bearer) -- callers name recipients and never hold SMTP
credentials:

```json
{"to": ["ops@example.com"], "subject": "Disk almost full", "body": "<p>…</p>", "format": "html"}
```

Each recipient gets their own message. Recipients must be bare addresses (no
names, commas or spaces, which apprise-go would split into more recipients);
the subject must be one line. 503 when no server is configured.

The server comes from the environment (`APPRISE_SMTP_*`) or from a file
(`APPRISE_SMTP_FILE`), not both. The file is read at startup and again on
**SIGHUP**, so the server can change without a restart; whatever writes the
file owns the setting (an operator, a mounted secret, an orchestrator's
template, such as a Nomad template with `change_mode = "signal"`). It is one
JSON object:

```json
{"host": "smtp.example.com", "port": 587, "username": "relay", "password": "…",
 "from": "Alerts <alerts@example.com>", "mode": "starttls", "verify": true, "auth": "plain"}
```

Every field but `host` and `from` is optional; `port` and `verify` may be
strings, as a template rendering every field alike produces. A missing file,
or one without a host, means no server. A reload that fails (unreadable,
invalid) keeps the server already loaded and logs why.

`POST /email/check` (Bearer) validates a server in the file's shape without
using or keeping it, so a writer can refuse a bad one before writing: 200 with
the server as it would be used (defaults filled in, no password), or 400 with
the reason.

**OAuth2 servers** (`auth: "oauth2"`): apprise-go's
mailto plugin only speaks AUTH PLAIN, so these are sent by apprise-go-api
itself with `net/smtp` and SASL XOAUTH2, one single-part message per
recipient, over the same `starttls`/`ssl` modes. The token is used as given
and never sent unencrypted (except to localhost). Providers' access tokens
usually expire within the hour, so this suits a long-lived token or one
refreshed by rewriting the file.

`GET /email` (Bearer) describes the server in use -- `source` is `file`,
`env` or `none` -- without its username or password.

## Configuration

| Variable | |
|---|---|
| `APPRISE_TOKEN` / `APPRISE_TOKEN_FILE` | Bearer token, required, ≥16 chars |
| `APPRISE_SCHEMES` | Comma-separated schemes to enable. Empty = every `http`-class scheme. `@http` stands for that set, so `@http,mailtos` adds SMTP |
| `APPRISE_ALLOW_CIDRS` | Ranges exempt from the egress filter, e.g. an internal ntfy |
| `APPRISE_MAX_TARGETS` | URLs per request (default 20) |
| `APPRISE_SMTP_FILE` | The SMTP server as a JSON file, re-read on SIGHUP (above). Not with `APPRISE_SMTP_*` |
| `APPRISE_SMTP_HOST` / `_PORT` / `_MODE` | The SMTP server, from the environment; mode `starttls` (587), `ssl` (465) or `insecure` (25) |
| `APPRISE_SMTP_USERNAME` / `_PASSWORD` (`_PASSWORD_FILE`) | Its credentials |
| `APPRISE_SMTP_AUTH` | `plain` (default, AUTH PLAIN through apprise-go) or `oauth2` (SASL XOAUTH2; the password is the bearer token) |
| `APPRISE_SMTP_FROM` / `_VERIFY` | Sender (`Name <addr>` allowed); TLS verification (default `true`) |
| `APPRISE_LISTEN` | Default `:8000` |
| `APPRISE_LOG_LEVEL` | `debug`, `info` (default), `warn`, `error` |

## Security model

**Egress filter.** Whoever configures a receiver chooses the URL, so without a
filter `json://consul.service.consul:8500/…` or `169.254.169.254` would be a
request made on their behalf. Every dial from net/http is checked in the
dialer's `Control` hook -- on the resolved address, so DNS rebinding and
redirects are covered -- and anything but public unicast is refused
(loopback, RFC 1918, link-local, CGNAT, NAT64 of those, reserved ranges).
apprise-go sends through `http.DefaultClient`'s transport when one is set;
`TestHTTPPluginsGoThroughTheEgressFilter` sends a real notification to prove
it, so a library change that stops honouring it fails CI.

**Scheme classes.** The filter only sees plugins that use net/http. Every
scheme is classified at build time by `internal/gen`, from apprise-go's own
source (SSA, following each plugin's constructor and methods):

| Class | Meaning | Enabled |
|---|---|---|
| `http` | sends through net/http only | by default |
| `socket` | own connections: SMTP, AMQP, MQTT, IRC, XMPP, SMPP, growl, APRS, rsyslog | only if named |
| `local` | desktop/D-Bus/exec/syslog | never |
| `unknown` | unresolved, or reaches an unreviewed module | never |

`socket` schemes bypass the filter: enable them only for URLs trusted callers
build. Email does not need one: `/email` points the mailto plugin at the
operator's server only, and `mailto` stays off for `/notify`.

Sends are serialised (apprise-go keeps per-send HTTP options in package state).

## New plugins

`schemes_gen.go` is generated (`go generate ./...` here) from the library in
this module, and CI fails if it is stale. A new plugin, whether ported here or
merged from upstream, therefore arrives with a regenerated table in the same
change: the diff shows its class, and merging enables it if it is `http`.
Pin a wrong classification in `policy.json`:

```json
{"overrides": {"somescheme": {"class": "socket", "reason": "dials through a held interface"}}}
```

The analysis is conservative where it can be -- a new third-party dependency
makes a plugin `unknown` until added to `reviewedModules` -- but it does not
follow calls through interfaces, so the diff is still reviewed.

`/schemes` and the startup log report `apprise_go` (the upstream apprise-go
release this fork is based on, e.g. `v0.4.1+fork`) and `apprise`, the Apprise
release the schemes follow (`UpstreamVersion` in `internal/version`).

## Running it

Run it as hardened as the image allows: a read-only root filesystem, all
capabilities dropped, `no_new_privileges`, the token from a secret store, and
no ingress beyond the services that send through it.

## Local development

From the repository root:

```bash
go generate ./cmd/apprise-go-api/...   # after changing a provider
go test ./cmd/apprise-go-api/...
docker build -t apprise-go-api:local .
```
