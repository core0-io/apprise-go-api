# Apprise port history

This fork is unraid/apprise-go (from v0.4.1) carried forward to follow
caronc/apprise directly. Each port is recorded below, newest first, so the
path from the base is kept: which Apprise release the code matches, what it
was ported from, and where the work is.

| Apprise | From | Status | Where |
|---|---|---|---|
| 2.4.0 | 2.1.0 | done, with gaps (below) | the commits after `chore(deps): upgrade Go dependencies` on v0.4.1, up to `fix: parity tables, captures and edge cases after the 2.4.0 port`; one port straight to 2.4.0 (2.2.0 and 2.3.0 not ported separately) |
| 2.1.0 | -- | base | unraid/apprise-go v0.4.1 (4f29206) |

For each port: add a row when it starts, and on finishing set the status to
done with the commit(s), the release notes covered, and anything left out
(services not ported, upstream changes judged not to apply, such as YAML
configuration loading). `UpstreamVersion` in apprise-go's `internal/version`
and the `apprise` field of apprise-go-api's `/schemes` always match the top
done row.

## 2.4.0 (from 2.1.0)

**Ported.** Every existing service's 2.2-2.4 changes the parity harness
shows, verified against goldens captured from Apprise 2.4.0 (with new cases
for each new behaviour): metadata refreshed for 164 providers; Basic auth
sends an empty password, never "None"; Revolt is Stoat (self-hosted servers,
every channel); the telegram, kudosity, stoat and stoats aliases; Bark,
pushplus, PushWard (end-to-end encryption), ServerChan (3 and Max), ntfy cloud
auth, Slack header limits, Lark/Feishu Markdown cards, Discord and Fluxer
embed fields (plus Discord's footer, link, thumbnail and mentions, missing
from upstream apprise-go), trigv, zulip, synology, xml, reddit, pagertree,
pushsafer, rsyslog's PRI; Markdown fenced code to HTML and `<` escaping;
ASCII-only email addresses; overflow limits. New services: CallMeMCP,
xMatters, Notifly, Notify!, Infobip, anypush, Telesign and NextMsg.

**Not ported (known gaps).** The other new services, declared in
`internal/notify/unsupported.go` so the schema tests cover
everything else: Azure Communication Services (acs), AWS End User Messaging
WhatsApp, Bale, CallMeBot, CM.com, CUPS and IPP printers, FireHydrant,
Groundmail, Gupshup, Instagram, KakaoTalk, Kaleyra, MAX, Nostr, OpsiMate,
Opush, SMSTunnel, Sparetext, Taskade, Teltonika, TextBee, Vikunja, VK, WAHA,
Whapi.Cloud and WirePusher. Port one by writing it in `internal/notify/`,
then `scaffold_provider.py`, cases and `update_golden.py`, and removing its
schemes from the gap list.

**Parity tests still failing**, for the gaps above: the two CLI help
comparisons (the new CLI options), and `TestSchemaInputsParityAllSchemas` for
26 schemes whose 2.4.0 `parse_url` result dictionaries the Go emulation in
`internal/notify/schema_inputs.go` does not yet reproduce (revolt/stoat,
json/xml/form/apprise/synology `path`, pushplus, pushward, fcm, mastodon,
telegram and kudosity aliases, wecom). That emulation reports parsed inputs
only; what these services send is checked by the goldens, which pass.
Everything else in apprise-go's suite passes against the 2.4.0 reference.

Also not ported: the `apprise` command's `--email-input` and
`--exit-codes=sysexits` options (the CLI help parity tests fail on them;
apprise-go-api uses only the library), Basic auth for a password-only URL
(`:pass@host`), and phone numbers written with spaces inside them, which
upstream keeps whole.

**Judged not to apply.** GHSA-cfp4-m43r-v9q4 and GHSA-rmjg-h4cf-m74j concern
upstream's YAML configuration loading, which apprise-go-api never does.

**Tooling added**: `regen_arg_rules.py`,
`regen_overflow_limits.py`, `scaffold_provider.py`, the shared
`canned_responses.json` for both request captures, and `body:<field>`
volatile body fields in parity manifests.

