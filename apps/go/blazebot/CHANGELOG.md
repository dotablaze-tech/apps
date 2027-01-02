# Changelog

This file was generated using [@jscutlery/semver](https://github.com/jscutlery/semver).

## [0.9.1](https://github.com/dotablaze-tech/apps/compare/blazebot-0.9.0...blazebot-0.9.1) (2027-01-02)

### Dependency Updates

* `go-blazebot` updated to version `0.8.1`

## [0.9.0](https://github.com/dotablaze-tech/apps/compare/blazebot-0.8.1...blazebot-0.9.0) (2027-01-02)

### Dependency Updates

* `go-blazebot` updated to version `0.8.0`

### Features

* **blazebot:** log missing Discord permissions at start ([ecc493e](https://github.com/dotablaze-tech/apps/commit/ecc493e97c0911bd3a46d6c61229a226696d49f2))

### Bug Fixes

* **blazebot:** announce a level up when the emblem is refused ([bfd21bd](https://github.com/dotablaze-tech/apps/commit/bfd21bd3b35ef1fbe2fbde646b67ee581c527779))
* **blazebot:** refuse a full audit log everyone can view ([44f70ac](https://github.com/dotablaze-tech/apps/commit/44f70ac2c31766a3a3d6d450b4a1a823e5eb8a03))
* **blazebot:** retry an auto-role Discord refused ([254907f](https://github.com/dotablaze-tech/apps/commit/254907f2958cea3a4ef704f0b63a1b01289e7d95))

## [0.8.1](https://github.com/dotablaze-tech/apps/compare/blazebot-0.8.0...blazebot-0.8.1) (2027-01-01)

### Dependency Updates

* `go-blazebot` updated to version `0.7.1`

## [0.8.0](https://github.com/dotablaze-tech/apps/compare/blazebot-0.7.0...blazebot-0.8.0) (2026-12-27)

### Features

* **bot-secrets:** store the bot keys as Kubernetes Secrets ([8f9e294](https://github.com/dotablaze-tech/apps/commit/8f9e2944ce56ebd4d5ca5edf2bbedf7346b64df2))

## [0.7.0](https://github.com/dotablaze-tech/apps/compare/blazebot-0.6.1...blazebot-0.7.0) (2026-12-24)

### Dependency Updates

* `go-blazebot` updated to version `0.7.0`

### Features

* **blazebot:** share members' own Twitch streams in a promo channel ([af73667](https://github.com/dotablaze-tech/apps/commit/af73667a533b61e826d314c7de5ea7892a11210b))

## [0.6.1](https://github.com/dotablaze-tech/apps/compare/blazebot-0.6.0...blazebot-0.6.1) (2026-12-24)

### Dependency Updates

* `go-blazebot` updated to version `0.6.1`

### Bug Fixes

* **blazebot:** keep an earned tier alone when its threshold rises ([a832a81](https://github.com/dotablaze-tech/apps/commit/a832a818243dcea05a2fb3629ab42346a327d55a))

## [0.6.0](https://github.com/dotablaze-tech/apps/compare/blazebot-0.5.3...blazebot-0.6.0) (2026-12-24)

### Dependency Updates

* `go-blazebot` updated to version `0.6.0`

### Features

* **blazebot:** report monthly level tiers with /levels stats ([7462c64](https://github.com/dotablaze-tech/apps/commit/7462c64e32c6dedb608630f20efa1e358b539db2))

## [0.5.3](https://github.com/dotablaze-tech/apps/compare/blazebot-0.5.2...blazebot-0.5.3) (2026-12-24)

### Bug Fixes

* **blazebot:** ship an arm64 binary in the arm64 image ([175658d](https://github.com/dotablaze-tech/apps/commit/175658d4baf998ed586d658aec9ae57a828b114c))

## [0.5.2](https://github.com/dotablaze-tech/apps/compare/blazebot-0.5.1...blazebot-0.5.2) (2026-12-23)

### Bug Fixes

* **blazebot:** write seeded secrets with check-and-set ([1997fe9](https://github.com/dotablaze-tech/apps/commit/1997fe95c8cfd0a6e02e62c773e7c46511f22ecd))

## [0.5.1](https://github.com/dotablaze-tech/apps/compare/blazebot-0.5.0...blazebot-0.5.1) (2026-12-08)

### Dependency Updates

* `go-blazebot` updated to version `0.5.1`

### Bug Fixes

* **blazebot:** default MODE to local ([0928de6](https://github.com/dotablaze-tech/apps/commit/0928de66a92a6210ea5e844d591c62413c426954))
* **blazebot:** drop events dispatched after shutdown began ([3ee9482](https://github.com/dotablaze-tech/apps/commit/3ee94827206cf47cc80204dc0ad1db980e4a47ac))
* **blazebot:** refuse a Live role the bot must not strip ([acdb9df](https://github.com/dotablaze-tech/apps/commit/acdb9dfde19004b55e106df9bb41068de98aed1f))
* **blazebot:** reject unknown guild config keys and read sections at boot ([7877722](https://github.com/dotablaze-tech/apps/commit/7877722bdbae80b92e53cdf4d327bdc40c388ea8))
* **blazebot:** report a lost gateway in the probes ([2ba4eda](https://github.com/dotablaze-tech/apps/commit/2ba4eda757752a13cb5b830aa37415f5d9c2d681))
* **blazebot:** stop polling for Twitch logins that do not exist ([c72ec43](https://github.com/dotablaze-tech/apps/commit/c72ec43ea133c271f00baa8bf35f9abedd6ae1cb))
* **blazebot:** treat a stream back within 15 minutes as the same session ([394761d](https://github.com/dotablaze-tech/apps/commit/394761d3ec1b7e98a464ce8a5d57c66a8b0371be))
* **blazebot:** warn when a compact subscription sets ping_role_id ([1af314b](https://github.com/dotablaze-tech/apps/commit/1af314b756368e7a5fa23283caaedaa5c6e8207a))

## [0.5.0](https://github.com/dotablaze-tech/apps/compare/blazebot-0.4.0...blazebot-0.5.0) (2026-12-08)

### Dependency Updates

* `go-blazebot` updated to version `0.5.0`

### Features

* **blazebot:** post the audit log to several channels by scope ([0516acb](https://github.com/dotablaze-tech/apps/commit/0516acbbbc1377cc91fea91e6a677e265cc2115c))

## [0.4.0](https://github.com/dotablaze-tech/apps/compare/blazebot-0.3.0...blazebot-0.4.0) (2026-12-04)

### Dependency Updates

* `go-blazebot` updated to version `0.4.0`

### Features

* **blazebot:** add the audit log module ([a26467d](https://github.com/dotablaze-tech/apps/commit/a26467d13441a6817e8e80ef1203b7c8fec6f0d0))

### Bug Fixes

* **blazebot:** do not log private channels by default ([8fec0bd](https://github.com/dotablaze-tech/apps/commit/8fec0bdd0037eb5e4ae3fbd372c21af34fe8a20a))

## [0.3.0](https://github.com/dotablaze-tech/apps/compare/blazebot-0.2.0...blazebot-0.3.0) (2026-12-04)

### Dependency Updates

* `go-blazebot` updated to version `0.3.0`

### Features

* **blazebot:** add the bot-managed Live role ([2ebe784](https://github.com/dotablaze-tech/apps/commit/2ebe784fca8831fdec2d8f42f1efedbd77554162))
* **blazebot:** add Twitch go-live alerts ([954e5d1](https://github.com/dotablaze-tech/apps/commit/954e5d1b472a3362befabf3deac3729f738deccf))
* **blazebot:** twitch posts carry brand art ([4926116](https://github.com/dotablaze-tech/apps/commit/4926116961e0812084fc981cb676c493f6036ca1))

### Bug Fixes

* **blazebot:** heal failed Live role changes without blocking ([a37ff9b](https://github.com/dotablaze-tech/apps/commit/a37ff9be01ff61bbc42dd116826668cd788c8c70))
* **blazebot:** request members before modules see the guild ([08f7645](https://github.com/dotablaze-tech/apps/commit/08f76454a1341cc79e1fe0643ad6bd93a670f571))
* **blazebot:** save stream state right after posting ([cb81cc0](https://github.com/dotablaze-tech/apps/commit/cb81cc0ccda4d6711ea1704904606c9bcc83ee65))

## [0.2.0](https://github.com/dotablaze-tech/apps/compare/blazebot-0.1.0...blazebot-0.2.0) (2026-12-04)

### Dependency Updates

* `go-blazebot` updated to version `0.2.0`

### Features

* **blazebot:** add /rank and /leaderboard ([571b6d7](https://github.com/dotablaze-tech/apps/commit/571b6d701f20a94794dc0f566a8eac41ecb70785))
* **blazebot:** award XP and assign level tier roles ([1c8db05](https://github.com/dotablaze-tech/apps/commit/1c8db050f6cdcf73b93a9ca7533ea402aec35a44))
* **blazebot:** import the MEE6 leaderboard ([81ba7f6](https://github.com/dotablaze-tech/apps/commit/81ba7f6dde3c13a38d4c0ffc12355d7fc1c3edcf))
* **blazebot:** levels posts carry brand art ([977a81a](https://github.com/dotablaze-tech/apps/commit/977a81ab0ea5b331788cd3eb782485fc9718f696))
* **blazebot:** welcome new members and grant auto-roles ([90ec23c](https://github.com/dotablaze-tech/apps/commit/90ec23c8e94e78b8bedba74d8480ad30e575b785))
* **blazebot:** welcome posts carry brand art ([888674d](https://github.com/dotablaze-tech/apps/commit/888674d35348d02dc3547172902b0aaceb80bf9b))

### Bug Fixes

* **blazebot:** limit auto-role catch-up to recent joins ([f21d258](https://github.com/dotablaze-tech/apps/commit/f21d258a7de3ce2d87ceaf03462baf9c56af953e))
* **blazebot:** migrate before an import dry run ([da55466](https://github.com/dotablaze-tech/apps/commit/da5546615f4d2c6fa24cfa98368cd108abc895b1))
* **blazebot:** refuse an import that lowers XP ([3539a10](https://github.com/dotablaze-tech/apps/commit/3539a1098efcb0e952e4faa92b92937a87c0a800))

## 0.1.0 (2026-12-04)

### Dependency Updates

* `go-blazebot` updated to version `0.1.0`

### Features

* **blazebot:** add the Discord bot app ([c851194](https://github.com/dotablaze-tech/apps/commit/c851194b57ed44894b483ff6a995e2c239bfba86))
* **blazebot:** add the feature tables for logging, levels, Twitch and welcome ([10f406a](https://github.com/dotablaze-tech/apps/commit/10f406ade35e2aaa7a5802b60936345317d3219a))

### Bug Fixes

* **blazebot:** ask for Attach Files in the invite URL ([19bec34](https://github.com/dotablaze-tech/apps/commit/19bec347d58ab7fba13af96d4da99365065ca937))
* **blazebot:** drain handlers before closing the database ([a56ed7c](https://github.com/dotablaze-tech/apps/commit/a56ed7cbf136d6ef144060ce11231779ef33f277))
* **blazebot:** refuse edited migrations and key stream state by broadcaster ([d09be86](https://github.com/dotablaze-tech/apps/commit/d09be8688d192cebe2bf0b9d27ef8e299fe968df))
* **blazebot:** send the Twitch check without a trailing newline ([6e1e382](https://github.com/dotablaze-tech/apps/commit/6e1e382449722a6759cdf539f10d2d4000c050d6))
