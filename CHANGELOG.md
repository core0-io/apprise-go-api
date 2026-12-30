# Changelog

## [Unreleased](https://github.com/core0-io/apprise-go-api/compare/2.4.0-4...14a836b86423de3d8dc76cc2f38e3dd66c90f3fd)

## [2.4.0-4](https://github.com/core0-io/apprise-go-api/compare/2.4.0-3...2.4.0-4) - 2026-12-30

### Features
* **api:** Basic auth, APPRISE_AUTH=none and urls as a string (#6) ([14a836b](https://github.com/core0-io/apprise-go-api/commit/14a836b86423de3d8dc76cc2f38e3dd66c90f3fd))

### Bug Fixes
* **notify:** check WxPusher acknowledgments before reporting success (#153) ([ca9015a](https://github.com/core0-io/apprise-go-api/commit/ca9015a7955afccc7d3b0e6c1f2af5edb26b1cc1))
* **deps:** update github.com/gomarkdown/markdown digest to 2fb8428 (#134) ([05c59b5](https://github.com/core0-io/apprise-go-api/commit/05c59b53f9fb8548f25837d6dbeaa2c0e65bd2df))
* **deps:** update fiatjaf.com/nostr digest to 8f05cbe (#150) ([d477343](https://github.com/core0-io/apprise-go-api/commit/d4773432404158ed435d342d1d225d76ea716274))
* **deps:** update module golang.org/x/crypto to v0.62.0 (#135) ([c23465a](https://github.com/core0-io/apprise-go-api/commit/c23465accb812ad24ccad84a095ffdea8cf9a0ce))

## [2.4.0-3](https://github.com/core0-io/apprise-go-api/compare/2.4.0-2...2.4.0-3) - 2026-12-29

### Features
* **api:** apprise-go-api, an HTTP service over upstream's 2.4.0 port ([21af94f](https://github.com/core0-io/apprise-go-api/commit/21af94fe5f858334bada63f10536f3289bca34f5))
* **notify:** mailto dials through DialControl; ?auth=oauth2 (XOAUTH2) ([93a40c0](https://github.com/core0-io/apprise-go-api/commit/93a40c0d6dbe0aa1edef39e219235b8da6215b5b))
* **parity:** port Apprise 2.4.0 (#145) ([b2f75df](https://github.com/core0-io/apprise-go-api/commit/b2f75df4ba41934712deaa840de41a64bf05c84a))

### Bug Fixes
* **notify:** PagerTree urgency is lowercased (2.4.0) ([671e192](https://github.com/core0-io/apprise-go-api/commit/671e19274d59d4f52b4a685c5a1a8508661651d4))
* **notify:** Discord and Fluxer embed fields, fences and mentions (2.4.0) ([dff9f2c](https://github.com/core0-io/apprise-go-api/commit/dff9f2ced6e9eca745b3ebc61706717224babe1b))
* **deps:** update module github.com/decred/dcrd/dcrec/secp256k1/v4 to v4.4.1 (#148) ([1d832d5](https://github.com/core0-io/apprise-go-api/commit/1d832d5cc51ec18c273d53b9cb6bf14684c2253f))
* **deps:** update module github.com/coder/websocket to v1.8.17 (#147) ([683227e](https://github.com/core0-io/apprise-go-api/commit/683227eaa2b2dad6b9e38f8dee2f94cab57e2748))

### Documentation
* master follows upstream's port; PORTS.md lists what is carried ([c251469](https://github.com/core0-io/apprise-go-api/commit/c2514691d65e08fe91c9928495f618a499e0edf4))

## [2.4.0-2](https://github.com/core0-io/apprise-go-api/compare/2.4.0-1...2.4.0-2) - 2026-12-21

### ⚠ BREAKING CHANGES
* **api:** drop the operator SMTP server; filter mailto through egress ([52bcb40](https://github.com/core0-io/apprise-go-api/commit/52bcb40bb492e27efe64509b59ec54cf6e9091b1))
* **api:** read the SMTP server from a file reloaded on SIGHUP ([ce9cef5](https://github.com/core0-io/apprise-go-api/commit/ce9cef5d4913412d8137b607a8873af4f14da03a))

### Features
* **api:** drop the operator SMTP server; filter mailto through egress ([52bcb40](https://github.com/core0-io/apprise-go-api/commit/52bcb40bb492e27efe64509b59ec54cf6e9091b1))
* **api:** read the SMTP server from a file reloaded on SIGHUP ([ce9cef5](https://github.com/core0-io/apprise-go-api/commit/ce9cef5d4913412d8137b607a8873af4f14da03a))

## [2.4.0-1](https://github.com/core0-io/apprise-go-api/compare/v0.4.1...2.4.0-1) - 2026-12-17

### Features
* **api:** apprise-go-api, an HTTP service over the library ([ef231a0](https://github.com/core0-io/apprise-go-api/commit/ef231a0a854c847454661cd62cd686349ff9ab74))
* anypush, Telesign and NextMsg (2.2-2.4 services) ([f102060](https://github.com/core0-io/apprise-go-api/commit/f102060ff3d95e97566a9719fbf9ed0a7d358906))
* xMatters, Notifly, Notify! and Infobip (2.2-2.4 services) ([d623829](https://github.com/core0-io/apprise-go-api/commit/d623829b6f099f5121b33dcd73d4b360215f493c))
* CallMeMCP; tooling for porting new services ([c85b7f1](https://github.com/core0-io/apprise-go-api/commit/c85b7f18972d2ab8c3362345ebf828d530feee01))
* Fluxer embed fields and mentions ([ec31957](https://github.com/core0-io/apprise-go-api/commit/ec3195721226e8123910c52108795d05c2ef4365))
* Discord embed fields, footer, link, thumbnail and mentions ([86085f2](https://github.com/core0-io/apprise-go-api/commit/86085f211563c673c66486be439be7664dc25336))
* Lark/Feishu Markdown cards; overflow limits from 2.4.0 ([e86ebff](https://github.com/core0-io/apprise-go-api/commit/e86ebffc488c579c16e14eb3242a424611976b27))
* pushplus 2.4.0 channels, friends, templates and callbacks ([0d6a036](https://github.com/core0-io/apprise-go-api/commit/0d6a03672410bf81b2095c0a3f55af525e9067a4))
* ServerChan3 and ServerChan Max; ?token=; success is code 0 ([e11beb7](https://github.com/core0-io/apprise-go-api/commit/e11beb7e1f80b644e6606729658f196270a12a7f))
* Bark 2.4.0 options and zero values ([96db316](https://github.com/core0-io/apprise-go-api/commit/96db316eb3448de63cbe0263206f21ed20c345d5))
* port 2.2-2.4 fixes for pushsafer, reddit, pagertree, slack, ntfy ([4b0eb07](https://github.com/core0-io/apprise-go-api/commit/4b0eb0708858cde88b922870c66710ea749b2528))
* port 2.4.0 changes to existing providers ([0da979c](https://github.com/core0-io/apprise-go-api/commit/0da979cef5cdf178aea3c89f38d7d759593c9306))
* target Apprise 2.4.0; refresh provider metadata ([c5b5e3b](https://github.com/core0-io/apprise-go-api/commit/c5b5e3bc064a6e165800f408f9ed54b54432f8aa))

### Bug Fixes
* parity tables, captures and edge cases after the 2.4.0 port ([6257f81](https://github.com/core0-io/apprise-go-api/commit/6257f8113b7e83dadd36e9c9488cbc8d6512afbf))
* email addresses are ASCII-only and must match in full (2.4.0) ([195276f](https://github.com/core0-io/apprise-go-api/commit/195276f93f830b69b83cd1c5c43fe87c971fe9e7))
* fenced code in Markdown to HTML, '<' escaped, rsyslog PRI ([5387980](https://github.com/core0-io/apprise-go-api/commit/53879803d9685ae2784cb935d7b2ebbf627384bd))
* Synology ?token= path and XML GET params ([2eca141](https://github.com/core0-io/apprise-go-api/commit/2eca141ad9b0dced8203f117463f861b04623ede))

### Documentation
* README for apprise-go-api; PORTS.md port history ([a32f034](https://github.com/core0-io/apprise-go-api/commit/a32f034fcbfbedcf792f53f035bd9f3852758dc4))

Earlier history is upstream's: [unraid/apprise-go's changelog to v0.4.1](https://github.com/unraid/apprise-go/blob/v0.4.1/CHANGELOG.md).
