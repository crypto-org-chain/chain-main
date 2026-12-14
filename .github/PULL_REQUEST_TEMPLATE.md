<!--
PR title: Conventional Commits, e.g. `fix(x/tieredrewards): ...`, `feat(app)!: ...` for breaking changes.
One lowercase imperative sentence stating the intent, no trailing period. It becomes the commit on `master`.
See https://github.com/crypto-org-chain/chain-main/blob/master/CONTRIBUTING.md#pr-titles
-->

## Problem

<!-- What is wrong or missing, and who it affects. Link the issue if there is one. -->

## Solution

<!-- What this PR changes and why this approach. -->

## Checklist

- [ ] I have read [CONTRIBUTING.md](https://github.com/crypto-org-chain/chain-main/blob/master/CONTRIBUTING.md).
- [ ] The branch is rebased on the latest `master`.
- [ ] Non-trivial changes have tests, and `make test` passes.
- [ ] `make lint` passes (run `make lint-fix` to format).
- [ ] Consensus-breaking changes have `!` in the title, migrations in the upgrade handler (`app/upgrades.go`), a note in `doc/release-notes/vN.md` and upgrade integration test coverage.
- [ ] After Go dependency changes, `gomod2nix.toml` is regenerated and `make vulncheck` is clean.
- [ ] If the change affects nodes or clients, the relevant integration tests pass (`make nix-integration-test-<suite>`).
- [ ] If users of the chain or binary see a change, `CHANGELOG.md` has one entry under `## UNRELEASED` ([format](https://github.com/crypto-org-chain/chain-main/blob/master/CONTRIBUTING.md#changelog)).
- [ ] I certify that my contribution is in accordance with the [Developer Certificate of Origin](https://github.com/crypto-org-chain/chain-main/blob/master/CONTRIBUTING.md#developer-certificate-of-origin).
