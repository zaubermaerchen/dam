# Release and Homebrew automation

Tag pushes matching the existing SemVer release format build seven archives, verify their contents, create `SHA256SUMS`, and publish a GitHub release. After that publication succeeds, a plain stable tag (`vX.Y.Z`) calls the [homebrew-tap shared workflow](https://github.com/zaubermaerchen/homebrew-tap/blob/main/docs/release-automation.md) to update `Formula/dam.rb`. Prerelease and build-metadata tags still publish releases but do not start a Homebrew update. Pull requests still run the release workflow's tests and builds without publishing.

## Immutable releases

The [release workflow](../.github/workflows/release.yml) passes all seven archives
and `SHA256SUMS` to one `gh release create --verify-tag --generate-notes` call.
GitHub CLI creates a draft, uploads the files, then publishes it. Leave the
draft untouched while the workflow runs. GitHub locks the tag and assets at
publication. Releases through `v0.6.0` predate this setting and remain unchanged.

### Recover from an interrupted upload

1. Wait for the Release run to finish. Check the exact tag in GitHub Releases.
   A failed run may already have published the release.
2. If the release is published, retry only failed downstream jobs such as
   Homebrew. To correct a published asset, commit the fix and push a new
   version tag. Identify the affected version in the new release notes.
3. If an incomplete draft belongs to this run, discard only that draft and
   keep the tag. Skip cleanup if there is no release.
4. For an unpublished version, resolve the failure and rerun **all jobs** of
   the original tag push. This rebuilds the archives even after the one-day
   Actions artifacts expire.

### Verify publication

From a dam checkout, set `tag` to the published version and run

```sh
gh api "repos/{owner}/{repo}/releases/tags/$tag" \
  --jq '{immutable, assets: [.assets[].name]}'
gh release verify "$tag"
```

Confirm that `immutable` is true and the release attestation verifies.
Expect `SHA256SUMS` and seven archives covering Linux, macOS and Windows on
amd64 and arm64, plus Linux on armv6. For a stable tag, also check that the
Homebrew job succeeded and opened the expected formula PR.

## Homebrew updates

The shared workflow reads the published release and checksums, tests the candidate formula on Linux and macOS, then opens a reviewable PR in `zaubermaerchen/homebrew-tap`. A maintainer merges that PR before the new formula is available through `brew update`.

Configure the following in the dam repository before publishing a stable release:

- Repository variable `HOMEBREW_TAP_APP_ID`: the GitHub App ID.
- Actions secret `HOMEBREW_TAP_APP_PRIVATE_KEY`: the App's PEM private key.

The App is installed only on `homebrew-tap`, with repository **Contents: read/write** and **Pull requests: read/write** permissions. The dam caller's `GITHUB_TOKEN` has `contents: read` for release metadata. The caller pins both the shared workflow and `automation-ref` to the same reviewed tap commit.

If the Homebrew update fails after the release is published, inspect the failed job and follow the [tap retry guidance](https://github.com/zaubermaerchen/homebrew-tap/blob/main/docs/release-automation.md). The release publisher refuses an existing release tag, so do not rerun that successful job to retry Formula updates. A run created before this caller was merged cannot gain the new job through a rerun.
