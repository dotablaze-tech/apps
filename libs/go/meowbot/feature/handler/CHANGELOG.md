# Changelog

This file was generated using [@jscutlery/semver](https://github.com/jscutlery/semver).

## [1.0.7](https://github.com/dotablaze-tech/apps/compare/go-meowbot-feature-handler-1.0.6...go-meowbot-feature-handler-1.0.7) (2027-01-02)

### Dependency Updates

* `go-meowbot-util` updated to version `1.0.1`

### Bug Fixes

* **meowbot:** ignore messages from unlisted guilds ([c2bc740](https://github.com/dotablaze-tech/apps/commit/c2bc740934617841cf1e604cb7cf8477b7e0c849))
* **meowbot:** ignore slash commands from unlisted guilds ([9efcf71](https://github.com/dotablaze-tech/apps/commit/9efcf7199f30aef1dccec1a50640c97653fcd8f5))

## [1.0.6](https://github.com/dotablaze-tech/apps/compare/go-meowbot-feature-handler-1.0.5...go-meowbot-feature-handler-1.0.6) (2027-01-01)

### Dependency Updates

* `go-meowbot-feature-db` updated to version `1.0.3`

## [1.0.5](https://github.com/dotablaze-tech/apps/compare/go-meowbot-feature-handler-1.0.4...go-meowbot-feature-handler-1.0.5) (2027-01-01)

### Dependency Updates

* `go-meowbot-feature-db` updated to version `1.0.2`

## [1.0.4](https://github.com/dotablaze-tech/apps/compare/go-meowbot-feature-handler-1.0.3...go-meowbot-feature-handler-1.0.4) (2026-12-29)

### Dependency Updates

* `go-meowbot-feature-db` updated to version `1.0.1`

### Bug Fixes

* **meowbot:** answer global /stats for someone without meows ([60cf8e8](https://github.com/dotablaze-tech/apps/commit/60cf8e819f62f3c220d0b141c2e1e3959336ab6f))
* **meowbot:** keep database errors out of Discord replies ([3dda44e](https://github.com/dotablaze-tech/apps/commit/3dda44ed2d3c2b44cbf222b34f203af670a5db45))

## [1.0.3](https://github.com/dotablaze-tech/apps/compare/go-meowbot-feature-handler-1.0.2...go-meowbot-feature-handler-1.0.3) (2026-12-24)

### Bug Fixes

* **meowbot:** refuse slash commands sent in direct messages ([9b991ac](https://github.com/dotablaze-tech/apps/commit/9b991ac586e1cc09e22071ecdbc7f778e2a98d35))

## [1.0.2](https://github.com/dotablaze-tech/apps/compare/go-meowbot-feature-handler-1.0.1...go-meowbot-feature-handler-1.0.2) (2026-12-02)

### Dependency Updates

* `go-meowbot-feature-state` updated to version `1.0.1`

### Bug Fixes

* **meowbot:** do not cache a streak that failed to load ([d1bcddf](https://github.com/dotablaze-tech/apps/commit/d1bcddfa9c38ed18b196189cacdc838e244612d7))
* **meowbot:** guard each guild's streak against concurrent events ([b67bc95](https://github.com/dotablaze-tech/apps/commit/b67bc95ca764cc150d0f03623a2c72b1aa6dafab))
* **meowbot:** persist streak resets ([5884feb](https://github.com/dotablaze-tech/apps/commit/5884feb95e1bc36025d6cf6107c12056785bc8c4))

## [1.0.1](https://github.com/dotablaze-tech/apps/compare/go-meowbot-feature-handler-1.0.0...go-meowbot-feature-handler-1.0.1) (2026-11-11)

### Bug Fixes

* **deps:** update module golang.org/x/crypto to v0.59.0 [security] ([a02ac9d](https://github.com/dotablaze-tech/apps/commit/a02ac9d8ddbbc2096713532d15b690ae1b3f1669))

## 1.0.0 (2026-10-19)

### Dependency Updates

* `go-meowbot-feature-db` updated to version `1.0.0`
* `go-meowbot-feature-state` updated to version `1.0.0`
* `go-meowbot-util` updated to version `1.0.0`

### ⚠ BREAKING CHANGES

* **meowbot:** add full meowbot implementation

### Features

* **meowbot:** add full meowbot implementation ([d7c2069](https://github.com/dotablaze-tech/platform/commit/d7c20695c350d14ef97f097c2d4ab6c7f614569c))
* **meowbot:** add meowbot app ([2e3f263](https://github.com/dotablaze-tech/platform/commit/2e3f263adb9f43f10fcfe050e465d213922618d9))
* **meowbot:** update message handler to ignore all bot messages ([ec70fd8](https://github.com/dotablaze-tech/platform/commit/ec70fd8526d8fdf2633572423741cdd8aabc519c))

### Bug Fixes

* **meowbot:** upgrade to Go 1.26 and patch x/crypto, x/net vulnerabilities ([cb58b25](https://github.com/dotablaze-tech/platform/commit/cb58b25b3a025be00032e62a7449a981966f9941))
* **release:** version go libs so tracked deps have tags ([a6ba997](https://github.com/dotablaze-tech/platform/commit/a6ba997933331710f1ed194cf1cf55768fe7b999))
