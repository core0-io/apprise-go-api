# What this fork carries

`main` is unraid/apprise-go's `main` with this repository's changes on top.
Upstream ports each Apprise release; this fork follows its port and carries
only what upstream does not have. Upstream's base and every change carried on
it are recorded here, so each upstream merge can drop what upstream has come
to cover.

| Apprise | Upstream apprise-go | Where |
|---|---|---|
| 2.4.0 | v0.4.2 (add9869) and its dependency updates (1d832d5) | `main` |

`UpstreamVersion` in `internal/version` and the `apprise` field of
apprise-go-api's `/schemes` always match the top row.

## Carried on top of upstream

**The HTTP API**: `cmd/apprise-go-api`, its Dockerfile and workflows. It needs
two library hooks:

- `notify.DialControl` (`internal/notify/deadline.go`): the API's egress
  filter checks the mailto plugin's SMTP dials too.
- mailto's `?auth=oauth2` (SASL XOAUTH2; `mailto_oauth2.go`). It is parsed but
  left out of mailto's schema, which stays identical to Apprise 2.4.0's
  (`TestSchemaMetadataParity`).

**Provider fixes** upstream's 2.4.0 port lacks. The parity cases named for
each fail on upstream's code and pass with ours, against goldens captured
from Apprise 2.4.0:

| Provider | Fix | Cases |
|---|---|---|
| Discord | embed fields from Markdown headings (`fields=no` turns them off), the footer and its image, code fences kept whole inside a field, `?ping=` mentions sent as `allow_mentions` | `discord/upstream240-*` |
| Fluxer | the same fences and `?ping=` mentions | `fluxer/upstream240-*` |
| PagerTree | `urgency` is lowercased | `pagertree/upstream240-upper` |

**Parity cases.** 65 cases from the fork's own 2.4.0 port that upstream's
suite lacks (the `upstream240-*` cases and the cases for CallMeMCP, xMatters,
Notifly, Notify!, Infobip, anypush, Telesign and NextMsg), across 34
providers. Apart from the fixes above, upstream's code already passes them;
they stay as regression cover.

**Releases and maintenance**: semantic-release tags (`2.4.0-N`) and the
weekly maintenance workflow, in place of upstream's knope releases, Renovate
and upstream-version sync.

## History

| Apprise | What | Where |
|---|---|---|
| 2.4.0 | rebased onto upstream's own 2.4.0 port (v0.4.2); the fixes above kept | `main` |
| 2.4.0 | the fork's own port from 2.1.0, with 26 services left unported; releases 2.4.0-1 and 2.4.0-2 | tag `2.4.0-2` (superseded; merged into `main` without its content) |
| 2.1.0 | base | unraid/apprise-go v0.4.1 (4f29206) |

Judged not to apply: GHSA-cfp4-m43r-v9q4 and GHSA-rmjg-h4cf-m74j concern
Apprise's YAML configuration loading, which apprise-go-api never does.
