# 🛠️ Dotablaze Tech Monorepo Tools

This directory contains helper scripts and tooling used across the Dotablaze Tech platform monorepo. These tools assist
with version management, refactoring, and automation of common developer workflows in a multi-language, multi-project
environment.

## 📂 Directory Contents

```
tools/
├── README.md           # This file
└── update-app.sh       # PR-based app version bump script for deployments
```

## 📜 Scripts

### `update-app.sh`

A script to bump the `appVersion` field in Helm chart files inside
the [dotablaze-tech/deployments](https://github.com/dotablaze-tech/deployments) repo through a pull request.

It authenticates as the release GitHub App, so the pull request triggers deployments' required checks and its merge
triggers deployments' push workflows (a `GITHUB_TOKEN` would do neither, and the org forbids Actions from creating
pull requests).

In CI it is not run by hand: the `update-app` Nx targets (`meowbot`, `blazebot`, `clipbot`) run
`bash tools/update-app.sh charts/<app>/Chart.yaml {version} {projectName}` as a `postTarget` of `version`, after
`build-image`, during the `release` job in `.github/workflows/ci.yml`. The script mints a fresh,
deployments-scoped installation token on every call from the `RELEASE_APP_ID` and `RELEASE_APP_PRIVATE_KEY` secrets, so
a long multi-image build cannot outlive it. The job fails before tagging if either secret is missing.

#### 📦 What it does:

- Reads the chart at the current `main` tip through the API and rewrites only the `appVersion:` line
- Commits it to `chore/<project_name>-appversion-<version>` (signed by GitHub) and opens a pull request
- Waits until every required status check of deployments `main` has reported and passed, rebase-merges the pull request, and confirms the new version is on `main`

#### ✅ Usage

```bash
RELEASE_APP_ID=<id> RELEASE_APP_PRIVATE_KEY=<pem> ./tools/update-app.sh <file_path> <version_number> <project_name>
```

**Example:**

```bash
UPDATE_APP_DRY_RUN=1 DEPLOYMENTS_TOKEN="$(gh auth token)" ./tools/update-app.sh charts/meowbot/Chart.yaml 1.3.2 meowbot
```

`DEPLOYMENTS_TOKEN` (a pre-minted token) is accepted instead of the App credentials for local runs.
`UPDATE_APP_DRY_RUN=1` shows the change and stops before creating a branch or pull request.

> ⚠️ **Warning:** Without `UPDATE_APP_DRY_RUN` this opens and merges a real pull request on the deployments repo.

#### 🩹 Recovery

If the script fails after tagging (it cannot mint a token, the pull request cannot be opened, checks failed or timed
out, the merge was refused, or the bump never reached `main`), the image is already published but nothing deploys it.
Every such failure prints a recovery line, and the pull request URL once one exists. Either:

- merge that pull request by hand once its required checks are green (rebase merge), or
- rerun the script locally with your own token. It reuses the open pull request, and a version already on `main` is a
  no-op: `DEPLOYMENTS_TOKEN="$(gh auth token)" bash tools/update-app.sh charts/<app>/Chart.yaml <version> <app>`

Rerunning the CI `release` job does **not** retry `update-app`: semver finds the existing tag, sees nothing to release,
and never reaches the `postTargets`.

`bash tools/update-app.sh --verify-only` (with the App credentials set) mints a token and reads the deployments repo
with it. CI runs it before anything is tagged. The script validates its arguments (`charts/<name>/Chart.yaml`, a
semantic version, `[a-z0-9-]+` project) before the first API call.

---

## 📌 Future Tools (Ideas)

This directory is designed to grow with the platform. Planned or proposed tooling includes:

- 🔄 Changelog automation and conventional commits enforcement
- 🧪 Test coverage reporters
- 🐳 Docker helpers for local multi-app development
- 🧹 Nx/Go workspace cleanup and refactor tools
- 📊 Dependency analysis and graph auditing

## 👀 See Also

- Platform Monorepo: [`../README.md`](../README.md)
- Nx CLI Reference: [https://nx.dev/cli](https://nx.dev/cli)
- Deployment Repository: [dotablaze-tech/deployments](https://github.com/dotablaze-tech/deployments)

---

Maintained by **@jdwillmsen** – Built to support all internal Dotablaze platform applications.
