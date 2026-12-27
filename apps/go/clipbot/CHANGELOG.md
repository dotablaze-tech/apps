# Changelog

This file was generated using [@jscutlery/semver](https://github.com/jscutlery/semver).

## [0.3.0](https://github.com/dotablaze-tech/apps/compare/clipbot-0.2.3...clipbot-0.3.0) (2026-12-27)

### Features

* **bot-secrets:** store the bot keys as Kubernetes Secrets ([8f9e294](https://github.com/dotablaze-tech/apps/commit/8f9e2944ce56ebd4d5ca5edf2bbedf7346b64df2))
* **clipbot:** read the clip command from Twitch chat and reply there ([eef3c33](https://github.com/dotablaze-tech/apps/commit/eef3c3342650a3c7533bf18220edb42dcbfb0047))

## [0.2.3](https://github.com/dotablaze-tech/apps/compare/clipbot-0.2.2...clipbot-0.2.3) (2026-12-27)

### Bug Fixes

* **clipbot:** keep the clip key when Vault cannot be read ([6736a13](https://github.com/dotablaze-tech/apps/commit/6736a139edf1a00a21b950afe08f7c5c4648a694))

## [0.2.2](https://github.com/dotablaze-tech/apps/compare/clipbot-0.2.1...clipbot-0.2.2) (2026-12-24)

### Bug Fixes

* **clipbot:** ship an arm64 binary in the arm64 image ([5fedc1a](https://github.com/dotablaze-tech/apps/commit/5fedc1aecb8659d03899f23f67cf02180902bfc2))

## [0.2.1](https://github.com/dotablaze-tech/apps/compare/clipbot-0.2.0...clipbot-0.2.1) (2026-12-07)

### Bug Fixes

* **clipbot:** stop seed script sending a trailing newline to Twitch ([1f4a347](https://github.com/dotablaze-tech/apps/commit/1f4a3473ec7559e524ae7a4c32dc8b72e6e05dbb))

## [0.2.0](https://github.com/dotablaze-tech/apps/compare/clipbot-0.1.0...clipbot-0.2.0) (2026-11-29)

### Features

* **clipbot:** add owner-run script to authorize and seed Vault ([200a12d](https://github.com/dotablaze-tech/apps/commit/200a12d181c46ce48fbcdc1ac4c88900847de0f4))

### Bug Fixes

* **clipbot:** capture the OAuth redirect and keep secrets out of argv ([937e697](https://github.com/dotablaze-tech/apps/commit/937e69709bdc659e0b913c45615d7c9347049778))
* **clipbot:** default the seeding script to the platform Vault ([34ed40c](https://github.com/dotablaze-tech/apps/commit/34ed40cd9c0883d903ede8556d384d1dd54243c2))
* **clipbot:** finish the seed script after authorize and keep the clip key ([f4ca05f](https://github.com/dotablaze-tech/apps/commit/f4ca05ff1b7238277dfdf079145b755134b4414e))

## 0.1.0 (2026-11-25)

### Features

* **clipbot:** add Twitch clip service for chat !clip command ([2f66d58](https://github.com/dotablaze-tech/apps/commit/2f66d58feacb54825213b08a9665004016ddbb23))
