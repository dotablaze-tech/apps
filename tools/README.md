# Release tooling

This repo holds no release scripts. The `appVersion` bump in
[dotablaze-tech/deployments](https://github.com/dotablaze-tech/deployments) is the shared
[`bump-app-version`](https://github.com/jdwlabs/.github/tree/main/actions/bump-app-version) action, pinned by commit
SHA in [`ci.yml`](../.github/workflows/ci.yml). The action's
[script](https://github.com/jdwlabs/.github/blob/main/tools/bump-app-version.sh) documents its inputs and behaviour.

## How a bump happens

The apps with a chart (`blazebot`, `clipbot`, `meowbot`) list `record-chart-bump` after `build-image` in the
`postTargets` of `version`, so it runs only once the image is pushed. The `release` job turns those records into the
`bump-chart` matrix, one job per released app. The action mints a deployments-scoped token from the release GitHub App,
opens `chore/<app>-appversion-<version>`, waits for the required checks, rebase-merges and confirms the version is on
`main`.

Before anything is tagged, `release` runs the same action with `verify-only`, so a bad key or a missing installation or
permission fails the run early.

## Recovering a failed bump

The image is published but nothing deploys it until the chart moves. Re-run the failed `bump-chart` job itself from the
Actions UI, not "Re-run failed jobs": if `release` also failed, that re-runs it first, it finds nothing to release and
the bump is skipped. It reuses the released version and the open pull request, and a version already on `main` is a no-op. Do not
re-run one that is older than the app's current `appVersion`: it would set the chart back.

Re-running the `release` job does **not** retry a bump: it finds nothing left to release.

To do it by hand, merge the open pull request once its required checks are green (rebase merge), or run the script from
a `jdwlabs/.github` checkout. This opens and merges a real pull request unless `BUMP_DRY_RUN=1`:

```bash
BUMP_DEPLOYMENTS_REPO=dotablaze-tech/deployments BUMP_TOKEN="$(gh auth token)" \
  bash tools/bump-app-version.sh charts/<app>/Chart.yaml <version> <app>
```
