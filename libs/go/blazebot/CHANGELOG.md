# Changelog

This file was generated using [@jscutlery/semver](https://github.com/jscutlery/semver).

## [0.8.1](https://github.com/dotablaze-tech/apps/compare/go-blazebot-0.8.0...go-blazebot-0.8.1) (2027-01-02)

### Bug Fixes

* **blazebot:** drop only the leave that belongs to a ban ([ba33b6b](https://github.com/dotablaze-tech/apps/commit/ba33b6bf00627c6d37679429c4a19285e90bb489))
* **blazebot:** skip a bot managed-role removal on kick or ban ([212e4fc](https://github.com/dotablaze-tech/apps/commit/212e4fcdf0a6f441522e87e2c27359e4ab65b77c))

## [0.8.0](https://github.com/dotablaze-tech/apps/compare/go-blazebot-0.7.1...go-blazebot-0.8.0) (2027-01-02)

### Features

* **blazebot:** log missing Discord permissions at start ([ecc493e](https://github.com/dotablaze-tech/apps/commit/ecc493e97c0911bd3a46d6c61229a226696d49f2))

### Bug Fixes

* **blazebot:** announce a level up when the emblem is refused ([bfd21bd](https://github.com/dotablaze-tech/apps/commit/bfd21bd3b35ef1fbe2fbde646b67ee581c527779))
* **blazebot:** refuse a full audit log everyone can view ([44f70ac](https://github.com/dotablaze-tech/apps/commit/44f70ac2c31766a3a3d6d450b4a1a823e5eb8a03))
* **blazebot:** retry an auto-role Discord refused ([254907f](https://github.com/dotablaze-tech/apps/commit/254907f2958cea3a4ef704f0b63a1b01289e7d95))

## [0.7.1](https://github.com/dotablaze-tech/apps/compare/go-blazebot-0.7.0...go-blazebot-0.7.1) (2027-01-01)

### Bug Fixes

* **blazebot:** change a role shared by two tiers only once ([0257387](https://github.com/dotablaze-tech/apps/commit/02573872161b0d8f87e25846c421a545e956e648))

## [0.7.0](https://github.com/dotablaze-tech/apps/compare/go-blazebot-0.6.1...go-blazebot-0.7.0) (2026-12-24)

### Features

* **blazebot:** share members' own Twitch streams in a promo channel ([af73667](https://github.com/dotablaze-tech/apps/commit/af73667a533b61e826d314c7de5ea7892a11210b))

## [0.6.1](https://github.com/dotablaze-tech/apps/compare/go-blazebot-0.6.0...go-blazebot-0.6.1) (2026-12-24)

### Bug Fixes

* **blazebot:** keep an earned tier alone when its threshold rises ([a832a81](https://github.com/dotablaze-tech/apps/commit/a832a818243dcea05a2fb3629ab42346a327d55a))

## [0.6.0](https://github.com/dotablaze-tech/apps/compare/go-blazebot-0.5.1...go-blazebot-0.6.0) (2026-12-24)

### Features

* **blazebot:** report monthly level tiers with /levels stats ([7462c64](https://github.com/dotablaze-tech/apps/commit/7462c64e32c6dedb608630f20efa1e358b539db2))

## [0.5.1](https://github.com/dotablaze-tech/apps/compare/go-blazebot-0.5.0...go-blazebot-0.5.1) (2026-12-08)

### Bug Fixes

* **blazebot:** default MODE to local ([0928de6](https://github.com/dotablaze-tech/apps/commit/0928de66a92a6210ea5e844d591c62413c426954))
* **blazebot:** drop events dispatched after shutdown began ([3ee9482](https://github.com/dotablaze-tech/apps/commit/3ee94827206cf47cc80204dc0ad1db980e4a47ac))
* **blazebot:** refuse a Live role the bot must not strip ([acdb9df](https://github.com/dotablaze-tech/apps/commit/acdb9dfde19004b55e106df9bb41068de98aed1f))
* **blazebot:** reject unknown guild config keys and read sections at boot ([7877722](https://github.com/dotablaze-tech/apps/commit/7877722bdbae80b92e53cdf4d327bdc40c388ea8))
* **blazebot:** report a lost gateway in the probes ([2ba4eda](https://github.com/dotablaze-tech/apps/commit/2ba4eda757752a13cb5b830aa37415f5d9c2d681))
* **blazebot:** stop polling for Twitch logins that do not exist ([c72ec43](https://github.com/dotablaze-tech/apps/commit/c72ec43ea133c271f00baa8bf35f9abedd6ae1cb))
* **blazebot:** treat a stream back within 15 minutes as the same session ([394761d](https://github.com/dotablaze-tech/apps/commit/394761d3ec1b7e98a464ce8a5d57c66a8b0371be))
* **blazebot:** warn when a compact subscription sets ping_role_id ([1af314b](https://github.com/dotablaze-tech/apps/commit/1af314b756368e7a5fa23283caaedaa5c6e8207a))

## [0.5.0](https://github.com/dotablaze-tech/apps/compare/go-blazebot-0.4.0...go-blazebot-0.5.0) (2026-12-08)

### Features

* **blazebot:** post the audit log to several channels by scope ([0516acb](https://github.com/dotablaze-tech/apps/commit/0516acbbbc1377cc91fea91e6a677e265cc2115c))

## [0.4.0](https://github.com/dotablaze-tech/apps/compare/go-blazebot-0.3.0...go-blazebot-0.4.0) (2026-12-04)

### Features

* **blazebot:** add the audit log module ([a26467d](https://github.com/dotablaze-tech/apps/commit/a26467d13441a6817e8e80ef1203b7c8fec6f0d0))

### Bug Fixes

* **blazebot:** do not log private channels by default ([8fec0bd](https://github.com/dotablaze-tech/apps/commit/8fec0bdd0037eb5e4ae3fbd372c21af34fe8a20a))
* **blazebot:** handle one message's events consistently ([7dbc276](https://github.com/dotablaze-tech/apps/commit/7dbc2767b858a84b0b78483c1dae72dcba2d50fe))
* **blazebot:** keep audit entries safe through shutdown ([372486e](https://github.com/dotablaze-tech/apps/commit/372486e4548b1197528f1e73f41589e352e4d605))
* **blazebot:** keep role diffs in order across handlers ([d648ab1](https://github.com/dotablaze-tech/apps/commit/d648ab1a084301c74ee105a6b2de2218d7b5ada5))
* **blazebot:** log attachments removed by an edit ([3e5bc9d](https://github.com/dotablaze-tech/apps/commit/3e5bc9d68ef65e4b8f30f48506f3312284bf74e2))
* **blazebot:** match role executors by add or remove ([aa924e1](https://github.com/dotablaze-tech/apps/commit/aa924e18cab85857cc57c6bca692869443b8a9a5))
* **blazebot:** name no executor when a delete cannot be attributed ([a5ab6e1](https://github.com/dotablaze-tech/apps/commit/a5ab6e1424976fa6313ac9eb4d77bbcd2fb4fae3))

## [0.3.0](https://github.com/dotablaze-tech/apps/compare/go-blazebot-0.2.0...go-blazebot-0.3.0) (2026-12-04)

### Features

* **blazebot:** add the bot-managed Live role ([2ebe784](https://github.com/dotablaze-tech/apps/commit/2ebe784fca8831fdec2d8f42f1efedbd77554162))
* **blazebot:** add Twitch go-live alerts ([954e5d1](https://github.com/dotablaze-tech/apps/commit/954e5d1b472a3362befabf3deac3729f738deccf))
* **blazebot:** twitch posts carry brand art ([4926116](https://github.com/dotablaze-tech/apps/commit/4926116961e0812084fc981cb676c493f6036ca1))

### Bug Fixes

* **blazebot:** heal failed Live role changes without blocking ([a37ff9b](https://github.com/dotablaze-tech/apps/commit/a37ff9be01ff61bbc42dd116826668cd788c8c70))
* **blazebot:** save stream state right after posting ([cb81cc0](https://github.com/dotablaze-tech/apps/commit/cb81cc0ccda4d6711ea1704904606c9bcc83ee65))

## [0.2.0](https://github.com/dotablaze-tech/apps/compare/go-blazebot-0.1.0...go-blazebot-0.2.0) (2026-12-04)

### Features

* **blazebot:** add /rank and /leaderboard ([571b6d7](https://github.com/dotablaze-tech/apps/commit/571b6d701f20a94794dc0f566a8eac41ecb70785))
* **blazebot:** add the MEE6 level curve ([544aaae](https://github.com/dotablaze-tech/apps/commit/544aaaedc864037e370b75bfa5c90079cd7c6dee))
* **blazebot:** award XP and assign level tier roles ([1c8db05](https://github.com/dotablaze-tech/apps/commit/1c8db050f6cdcf73b93a9ca7533ea402aec35a44))
* **blazebot:** import the MEE6 leaderboard ([81ba7f6](https://github.com/dotablaze-tech/apps/commit/81ba7f6dde3c13a38d4c0ffc12355d7fc1c3edcf))
* **blazebot:** levels posts carry brand art ([977a81a](https://github.com/dotablaze-tech/apps/commit/977a81ab0ea5b331788cd3eb782485fc9718f696))
* **blazebot:** welcome new members and grant auto-roles ([90ec23c](https://github.com/dotablaze-tech/apps/commit/90ec23c8e94e78b8bedba74d8480ad30e575b785))
* **blazebot:** welcome posts carry brand art ([888674d](https://github.com/dotablaze-tech/apps/commit/888674d35348d02dc3547172902b0aaceb80bf9b))

### Bug Fixes

* **blazebot:** count only messages that earned XP ([68807f3](https://github.com/dotablaze-tech/apps/commit/68807f3538ef535016756e113c98e307cf3313c1))
* **blazebot:** limit auto-role catch-up to recent joins ([f21d258](https://github.com/dotablaze-tech/apps/commit/f21d258a7de3ce2d87ceaf03462baf9c56af953e))
* **blazebot:** never re-add an auto-role a moderator removed ([66b19de](https://github.com/dotablaze-tech/apps/commit/66b19de9af285fa02098ffc3752e9899357571b1))
* **blazebot:** re-read XP before backfilling tier roles ([914b41e](https://github.com/dotablaze-tech/apps/commit/914b41ea7e1545cb14f7bb1a628daa424cc7d1e0))
* **blazebot:** refuse an import that lowers XP ([3539a10](https://github.com/dotablaze-tech/apps/commit/3539a1098efcb0e952e4faa92b92937a87c0a800))

## 0.1.0 (2026-12-04)

### Features

* **blazebot:** add libs for config, store, router and probes ([9aafc61](https://github.com/dotablaze-tech/apps/commit/9aafc61b1026a69e005234af04f6cab7b7ea4ed3))
* **blazebot:** add the feature tables for logging, levels, Twitch and welcome ([10f406a](https://github.com/dotablaze-tech/apps/commit/10f406ade35e2aaa7a5802b60936345317d3219a))

### Bug Fixes

* **blazebot:** drain handlers before closing the database ([a56ed7c](https://github.com/dotablaze-tech/apps/commit/a56ed7cbf136d6ef144060ce11231779ef33f277))
* **blazebot:** refuse edited migrations and key stream state by broadcaster ([d09be86](https://github.com/dotablaze-tech/apps/commit/d09be8688d192cebe2bf0b9d27ef8e299fe968df))
