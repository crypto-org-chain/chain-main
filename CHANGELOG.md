# Changelog

## UNRELEASED

*December 17, 2026*

## v9.0.0

### Improvements

- [#1329](https://github.com/crypto-org-chain/chain-main/pull/1329) feat!: Cosmos-sdk v0.55 integration, see `doc/release-notes/v9.md`.
- [#1328](https://github.com/crypto-org-chain/chain-main/pull/1328) feat!: v9 upgrade with cometbft v0.38.26 to verify ML-DSA-65 IBC headers.
- [#1304](https://github.com/crypto-org-chain/chain-main/pull/1304) feat(upgrade): add module account converter for upgrade.
- [#1335](https://github.com/crypto-org-chain/chain-main/pull/1335) feat!: zero new minting and 50B Strategic Reserve burn (ADR 008)

### Bugfixes

- [#1330](https://github.com/crypto-org-chain/chain-main/pull/1330) fix(app)!: register the historical `ParameterChangeProposal` content type so proposals stored before the `x/params` module removal decode again. A transaction carrying that content now decodes and is rejected when the governance message is handled instead of by the tx decoder, so it pays a fee and bumps the account sequence.
- [#1324](https://github.com/crypto-org-chain/chain-main/pull/1324) fix: bound memory of tx search by event queries.
- [#1325](https://github.com/crypto-org-chain/chain-main/pull/1325) fix(ci): convert integration test coverage with the Go toolchain that built the test binary.
- [#1305](https://github.com/crypto-org-chain/chain-main/pull/1305) fix(x/tieredrewards): block vesting accounts from creating tier positions.
- [#1308](https://github.com/crypto-org-chain/chain-main/pull/1308) fix(x/tieredrewards)!: harden position delegator address derivation against pre-creation squatting. 
- [#1311](https://github.com/crypto-org-chain/chain-main/pull/1311) fix(ci): upgrade nixPkgs to latest 25.11 latest patch.
- [#1312](https://github.com/crypto-org-chain/chain-main/pull/1312) fix(x/nft): validate denom `Id` (IBC-aware) instead of `Name` in genesis, so denoms with free-form names round-trip through export/import.
- [#1331](https://github.com/crypto-org-chain/chain-main/pull/1331) fix(x/tieredrewards)!: use bond denom balance for rewards pool check and position withdrawals.
- [#1332](https://github.com/crypto-org-chain/chain-main/pull/1332) fix(app)!: reject transaction fees in denoms other than the bond denom, disable `MsgDepositValidatorRewardsPool` and `MsgFundCommunityPool` and remove non-bond denoms from distribution state in the v9 upgrade.
- [#1354](https://github.com/crypto-org-chain/chain-main/pull/1354) fix(app): ignore the inter-block cache to stop stale reads diverging the app hash.
- [#1356](https://github.com/crypto-org-chain/chain-main/pull/1356) fix(app)!: fund the croeseid reserve burn from the reserve account.
- [#1355](https://github.com/crypto-org-chain/chain-main/pull/1355) fix(deps): pin cosmos-sdk to the check state and inter-block cache fixes.

### Chores

- [#1298](https://github.com/crypto-org-chain/chain-main/pull/1298) disable ICS-721
- [#1310](https://github.com/crypto-org-chain/chain-main/pull/1310) chore(integration_tests): build upgrade-test binaries from source via flakes.
- [#1336](https://github.com/crypto-org-chain/chain-main/pull/1336) chore(deps): pin cronos-store to v1.10.0 and iavl to crypto-org-chain release/v1.2.x
- [#1337](https://github.com/crypto-org-chain/chain-main/pull/1337) chore(deps): pin ibc-go to v11.2.1-rc.2-cronos, see `doc/release-notes/v9.md`.
- [#1350](https://github.com/crypto-org-chain/chain-main/pull/1350) chore(deps): bump go to 1.26.12.

## v7.1.0

### Improvements

- [#1295](https://github.com/crypto-org-chain/chain-main/pull/1295) chore(x/nft): pre-allocate slice in GetCollections to avoid repeated reallocs.
- [#1284](https://github.com/crypto-org-chain/chain-main/pull/1284) feat(x/tieredrewards): add gRPC queries and CLI commands to list positions by tier id.
- [#1293](https://github.com/crypto-org-chain/chain-main/pull/1293) feat(x/tieredrewards)!: remove `MsgTierDelegate` - this message was only reachable as a recovery path for fully-slashed positions.

### Bugfixes

- [#1297](https://github.com/crypto-org-chain/chain-main/pull/1297) feat(x/tieredrewards): fix: remove UpdateBonusCheckpoints call from AddToTierPosition and ExitDelegationFromTier. Disallow AddToTierPosition if position is undelegated.

*Apr 25, 2026*

## v7.0.0

### Features

- [#1261](https://github.com/crypto-org-chain/chain-main/pull/1261) Implement tokenomics (inflation decay, base rewards topup and tiered rewards module)
- [#1265](https://github.com/crypto-org-chain/chain-main/pull/1265) feat(x/tieredrewards): add MsgExitTierWithDelegation - allow position to exit tier by transferring delegation back to owner directly.
- [#1269](https://github.com/crypto-org-chain/chain-main/pull/1269) feat(x/tieredrewards): MsgClaimTierRewards now accepts multiple position IDs to claim rewards in a single transaction.
- [#1271](https://github.com/crypto-org-chain/chain-main/pull/1271) feat(x/tieredrewards): add initial tier definitions in upgrade handler and allow zero MinLockAmount.
- [#1272](https://github.com/crypto-org-chain/chain-main/pull/1272) feat(x/tieredrewards): claim bonus rewards lazily upon validator event (unbonding/slashing), amount should be zero when delegated and populated when position is undelegated
- [#1275](https://github.com/crypto-org-chain/chain-main/pull/1275) feat(x/tieredrewards): update testnet upgrade params and tiers.
- [#1292](https://github.com/crypto-org-chain/chain-main/pull/1292) feat: fetch position delegation state from staking module.

### Improvements

- [#1169](https://github.com/crypto-org-chain/chain-main/pull/1169) Update linter and tidy up code
- [#1175](https://github.com/crypto-org-chain/chain-main/pull/1175) Add maxsupply module
- [#1181](https://github.com/crypto-org-chain/chain-main/pull/1181) Fix Makefile chaindImage remote build env wrong check + add script to run chain locally
- [#1182](https://github.com/crypto-org-chain/chain-main/pull/1182) Refactor script to run chain locally to use daemon in default go PATH
- [#1185](https://github.com/crypto-org-chain/chain-main/pull/1185) Error deleting legacy versions bug.
- [#1189](https://github.com/crypto-org-chain/chain-main/pull/1189) versiondb interface mismatch.
- [#1196](https://github.com/crypto-org-chain/chain-main/pull/1196) ci: use golangci-lint run --fix.
- [#1200](https://github.com/crypto-org-chain/chain-main/pull/1200) feat: use cronos store and rocksdb v9.11.2.
- [#1203](https://github.com/crypto-org-chain/chain-main/pull/1203) feat: use cosmos-sdk v0.53.4.
- [#1205](https://github.com/crypto-org-chain/chain-main/pull/1205) Bump module version to v8 to follow semver convention
- [#1170](https://github.com/crypto-org-chain/chain-main/pull/1170) Use maps.Copy for cleaner map handling

### Bugfixes

- [#1273](https://github.com/crypto-org-chain/chain-main/pull/1273) fix(x/tieredrewards): claim pending rewards in redelegation slash.
- [#1209](https://github.com/crypto-org-chain/chain-main/pull/1209) Patch comet bft (GHSA-hrhf-2vcr-ghch)
- [#1252](https://github.com/crypto-org-chain/chain-main/pull/1252) fix: reject nft-transfer sends on non-nft port.
- [#1256](https://github.com/crypto-org-chain/chain-main/pull/1256) fix(nft): owner key parsing for IBC-received NFTs.
- [#1260](https://github.com/crypto-org-chain/chain-main/pull/1260) chore(lint): skip running nixfmt in vendor folder
- [#1262](https://github.com/crypto-org-chain/chain-main/pull/1262) fix(x/nft-transfer): IBC NFT class creation passes voucher class ID as denom name instead of empty string.
- [#1263](https://github.com/crypto-org-chain/chain-main/pull/1263) fix: remove unused error codes in tieredrewards module
- [#1267](https://github.com/crypto-org-chain/chain-main/pull/1267) fix: refactor and add back error codes for tieredrewards module
- [#1276](https://github.com/crypto-org-chain/chain-main/pull/1276) fix: add missing cli queries.
- [#1282](https://github.com/crypto-org-chain/chain-main/pull/1282) fix: flaky test_begin_blocker_halt_on_excess_supply.
- [#1285](https://github.com/crypto-org-chain/chain-main/pull/1285) fix(x/tieredrewards): indidivual delegation for each position.
- [#1290](https://github.com/crypto-org-chain/chain-main/pull/1290) fix: revert removal of tieredrewards module account for consistency.

### Chores

- [#1266](https://github.com/crypto-org-chain/chain-main/pull/1266) chore(deps): bump ibc to 10.5.1

*July 9, 2025*

## v6.0.0-2

- [#1174](https://github.com/crypto-org-chain/chain-main/pull/1174) Replace cosmos sdk fork with official version.

*May 26, 2025*

## v6.0.0

- [#1023](https://github.com/crypto-org-chain/chain-main/pull/1023) Integrate sdk 0.47
- [#1044](https://github.com/crypto-org-chain/chain-main/pull/1044) Revert the protobuf package name changes introduced in #1023.
- [#1060](https://github.com/crypto-org-chain/chain-main/pull/1060) Upgrade rocksdb to `v9.2.1` and bump versiondb.
- [#1061](https://github.com/crypto-org-chain/chain-main/pull/1061) Integrate sdk 0.50.
- [#1068](https://github.com/crypto-org-chain/chain-main/pull/1068) Upgrade ibc-go to `v8.3.2` and remove icaauth module.
- [#1084](https://github.com/crypto-org-chain/chain-main/pull/1084) Add MsgModuleQuerySafe in allowed messages for ica host param.
- [#1086](https://github.com/crypto-org-chain/chain-main/pull/1086) Upgrade ibc-go to `v8.4.0`.
- [#1087](https://github.com/crypto-org-chain/chain-main/pull/1087) Ensure expedited related gov params pass the basic validation.
- [#1088](https://github.com/crypto-org-chain/chain-main/pull/1088) Upgrade solomachine to `v0.1.4` and ibc-go to `v8.5.1`.
* [#1091](https://github.com/crypto-org-chain/chain-main/pull/1091) Update cometbft to `0.38.13`, sdk to `v0.50.10` and memiavl to latest.
- [#1091](https://github.com/crypto-org-chain/chain-main/pull/1091) Upgrade cometbft to v0.38.13, cosmos-sdk to `v0.50.10`.
- [#1099](https://github.com/crypto-org-chain/chain-main/pull/1099) Avoid negative coin amount error when query supply liquid of non BaseCoinUnit.
- [#1157](https://github.com/crypto-org-chain/chain-main/pull/1157) Cache index/filters in rocksdb application.db to reduce ram usage.
- [#1153](https://github.com/crypto-org-chain/chain-main/pull/1153) Add x/circuit module.
- [#1153](https://github.com/crypto-org-chain/chain-main/pull/1153) Add Cosmos SDK v0.47 and v0.50 upgrade.
- [#1153](https://github.com/crypto-org-chain/chain-main/pull/1153) Cronos POS v6 is not released.
- [#1160](https://github.com/crypto-org-chain/chain-main/pull/1160) Add x/circuit test cases in upgrade test
- [#1160](https://github.com/crypto-org-chain/chain-main/pull/1160) Refactor integration tests to use more meaningful name

*April 28, 2025*

## v5.0.2

### Bug Fixes

* [#1150](https://github.com/crypto-org-chain/chain-main/pull/1150) Upgrade math and cosmos sdk to latest to include bug fix.

*Mar 13, 2025*

## v5.0.1

### Bug Fixes

- [#1134](https://github.com/crypto-org-chain/chain-main/pull/1134) Merge commit from fork.

*Mar 3, 2025*

## v5.0.0

### State Machine Breaking

- [#1125](https://github.com/crypto-org-chain/chain-main/pull/1125) Cronos New Golden Age.

*Dec 6, 2023*

## v4.2.8

- [#991](https://github.com/crypto-org-chain/chain-main/pull/991) Update cometbft `v0.34.29` with several minor bug fixes and low-severity security-fixes.
- [#998](https://github.com/crypto-org-chain/chain-main/pull/998) Port halt-height fix from sdk
- [#1002](https://github.com/crypto-org-chain/chain-main/pull/1002) Update to latest memiavl version
- [#1004](https://github.com/crypto-org-chain/chain-main/pull/1004) Update rocksdb dependency to 8.1.1.
- [#1009](https://github.com/crypto-org-chain/chain-main/pull/1009) Update memiavl to c575f4797ca4, update cosmos-sdk to v0.46.15.
- [#1010](https://github.com/crypto-org-chain/chain-main/pull/1010) Bump librocksdb to 8.5.3
- [#1019](https://github.com/crypto-org-chain/chain-main/pull/1019) Limit the length of NFTTransfer fields.

*Jun 14, 2023*

## v4.2.7

- [#975](https://github.com/crypto-org-chain/chain-main/pull/975) Integrate local state-sync commands.
- [#988](https://github.com/crypto-org-chain/chain-main/pull/988) Release testnet binaries together.
- [#989](https://github.com/crypto-org-chain/chain-main/pull/989) Integrate memiavl feature.

*Jun 9, 2023*

## v4.2.6

- [#986](https://github.com/crypto-org-chain/chain-main/pull/986) Patch barberry.

*May 30, 2023*

## v4.2.5

- [#974](https://github.com/crypto-org-chain/chain-main/pull/974) Update ibc-go to `v5.2.1`.
- [#983](https://github.com/crypto-org-chain/chain-main/pull/983) Revert accidental breaking change in `v4.2.4`.

*April 27, 2023*

## v4.2.4

- [#927](https://github.com/crypto-org-chain/chain-main/pull/927) Integrate versiondb.
- [#942](https://github.com/crypto-org-chain/chain-main/pull/942) Update cosmos-sdk to `v0.46.12` to support `iavl-lazy-loading`.
- [#946](https://github.com/crypto-org-chain/chain-main/pull/946) Update nixpkgs to release-22.11 and go version to 1.20.3.

*February 20, 2023*

## v4.2.3
Cosmos SDK was upgraded to v0.46.10 and binaries are built with go 1.20.1.

### Improvements
- [925](https://github.com/crypto-org-chain/chain-main/issues/925) Cosmos SDK was upgraded to v0.46.10 

*January 3, 2023*

## v4.2.2
The ibc-go was upgraded to v5.2.0

### Improvements
- [912](https://github.com/crypto-org-chain/chain-main/issues/912) ibc-go was upgraded to v5.2.0

*December 14, 2022*

## v4.2.1
The Cosmos SDK was upgraded to v0.46.7 and binaries are built with go 1.19.4.

### Improvements
- [909](https://github.com/crypto-org-chain/chain-main/issues/909) Cosmos SDK upgraded to v0.46.7

*December 6, 2022*

## v4.2.0
The upgrade plan name was changed to "v4.2.0" (from "v4.0.0") which adds several other
messages to the ICA allowlist (missing staking messages and ICS721).

### Improvements
- [905](https://github.com/crypto-org-chain/chain-main/pull/905) ics23 was bumped to the official 0.9 release.

*December 1, 2022*

## v4.1.3

A bug fix and upgrade to Cosmos SDK to the latest v0.46.x revision and Tendermint to 0.34.24.

### Bug Fixes
- [903](https://github.com/crypto-org-chain/chain-main/pull/903) Fixed denomID and tokenID splitting logic when denom has ibc

### Improvements
- [904](https://github.com/crypto-org-chain/chain-main/pull/904) Cosmos SDK to the latest v0.46.x revision and Tendermint to 0.34.24.

*November 21, 2022*

## v4.1.2

Upgrade to Cosmos SDK to v0.46.6.

### Improvements
- [899](https://github.com/crypto-org-chain/chain-main/pull/899) upgraded Cosmos SDK to v0.46.6.


*November 18, 2022*

## v4.1.1

Upgrade to Cosmos SDK to v0.46.5 and Tendermint to v0.34.23.

### Improvements
- [897](https://github.com/crypto-org-chain/chain-main/pull/897) upgraded Cosmos SDK to v0.46.5 and Tendermint to v0.34.23.

*November 11, 2022*

## v4.1.0

Upgrade to Cosmos SDK to v0.46.5+ and ibc-go to 5.1.

### Improvements
- [896](https://github.com/crypto-org-chain/chain-main/pull/896) upgraded Cosmos SDK to v0.46.5+ and ibc-go to 5.1

*November 2, 2022*

## v4.0.1

A small fix on top of `v4.0.0` and upgrade to Cosmos SDK v0.46.4.

### Improvements
- [890](https://github.com/crypto-org-chain/chain-main/pull/890) added IAVL configuration flags

*October 31, 2022*

## v4.0.0

This is the release of Cronos.org Chain's `v4.0.0`. It contains following changes (when compared with `v3`):

## Added

- Support for interchain accounts. #730 #732 #733
- IBC Fee middleware for incentivizing relayers. #763 #834 
- Add support for NFT transfer via IBC. #860 
- Set default `min_commission_rate` to `5%`. #845 

## Changed

- Upgrade `cosmos-sdk` to `v0.46.3+` and `ibc-go` to `v5.0.1`. #850 #869 #884
- Changed go version to `1.19`. #884
- Change the default priority mechanism to be based on gas price
- Add `url` in `x/nft`'s `Denom`.  #860 

## Deprecated

- Marked `x/supply` module, including its CLI and gRPC, as deprecated. #724

## Security

- Security fixes for Swagger UI. #704

*March 1, 2022*

## v3.3.4

This version is identical to v3.3.3, but 

- Bump `cosmos-sdk`, `ibc-go` and `tendermint` to latest minor versions. #711
- Upgrade Swagger UI version for security fixes. #704

*December 6, 2021*

## v3.3.3
This version is identical to v3.3.2, but 
Cosmos SDK was upgraded to 0.44.5 and Tendermint was upgraded to v0.34.15
(the previous versions contain potential concurrency-related bugs).


*November 29, 2021*

## v3.3.2
This version is identical to v3.3.1, but it's compiled with Go 1.17 and the Cosmos SDK was updated to 0.44.4
which contains a fix for the vesting account migrations (the workaround was removed).


*November 25, 2021*

## v3.3.1
This version is identical to v3.3.0, but its bundled swagger-ui was updated to a newer version
(the previous version contained a potential reflective XSS vulnerability) and a workaround
for vesting account migrations was added in the upgrade handler.

### Bug Fixes
- [679](https://github.com/crypto-org-chain/chain-main/pull/679) workaround for vesting account migrations in the upgrade handler

### Improvements
- [678](https://github.com/crypto-org-chain/chain-main/pull/678) swagger ui updated to 4.1.0


*November 10, 2021*

## v3.3.0
This version is identical to v3.2.0, but ibc-go was upgraded to 2.0.0, Cosmos SDK to 0.44.3,
and Tendermint was upgraded to v0.34.14.

### Improvements
- [665](https://github.com/crypto-org-chain/chain-main/pull/665) default gRPC config listening on 127.0.0.1

*September 30, 2021*

## v3.2.0
This version is identical to the v3.1.1, but did the following dependency upgrades:
- ibc-go was upgraded to 1.2.0;
- tendermint was upgraded to v0.34.13;
- Cosmos SDK was upgraded to 0.44.1.

The upgraded Cosmos SDK version contains a fix for the upgrade non-determinism issue
that was discovered during upgrade testing.

*WARNING*: DO NOT upgrade to this binary yet; instructions are going to be published later
on https://docs.cronos.org/

*September 7, 2021*

## v3.1.1
This version is identical to the v3.1.0, but updated the ibc-go dependency to 1.1.0.
*WARNING*: DO NOT upgrade to this binary yet; instructions are going to be published later
on https://docs.cronos.org/


*September 2, 2021*

## v3.1.0
This version is identical to the v3.0.1, but updated the Cosmos SDK dependency to 0.44.0 which contains a consensus-breaking security patch.
*WARNING*: DO NOT upgrade to this binary yet; instructions are going to be published later
on https://docs.cronos.org/

*August 26, 2021*

## v3.0.1
This version is identical to the v3.0.0, but updated the IBC dependency to 1.0.1 which contains a security patch.
*WARNING*: DO NOT upgrade to this binary yet; instructions are going to be published later
on https://docs.cronos.org/

*August 23, 2021*

## v3.0.0
This version is meant for the "Draco II" mainnet upgrade to enable easier native token issuance via IBC solo machines. It is based on IBC 1.0 and Cosmos SDK 0.43.0 which 
contain several new features (such as the feegrant and authz modules), bug fixes (such as the vesting account bug fix)
and breaking changes. For more details, please see the [Cosmos SDK](https://github.com/cosmos/cosmos-sdk/releases/tag/v0.43.0)
and [ibc-go](https://github.com/cosmos/ibc-go/releases/tag/v1.0.0) release notes.
In addition to that, it also uses Tendermint v0.34.12.
*WARNING*: DO NOT upgrade to this binary yet; instructions are going to be published later
on https://docs.cronos.org/

*August 6, 2021*

## v2.1.2
This version is based on Cosmos SDK 0.42.9 which, among other changes, contains a fix for the non-deterministic app hash mismatch
issues after node restarts or state sync.

*July 12, 2021*

## v2.1.1
This version is based on Cosmos SDK 0.42.7 which, among other changes, contains additional state sync-related fixes.

*June 22, 2021*

## v2.1.0
This version is based on Cosmos SDK 0.42.6 and Tendermint 0.34.11 which, among other changes, contain state sync-related fixes.

### Features
- [565](https://github.com/crypto-org-chain/chain-main/pull/565) NFT module query denom by name

*May 18, 2021*

## v2.0.1
This released version is the same as v2.0.0, but contains an upgrade-critical fix.
NOTE that the upgrade plan name is still expected to be "v2.0.0".
*WARNING*: please follow the upgrade instructions described here: https://docs.cronos.org/for-node-hosts/running-nodes/cronos-mainnet

### Bug Fixes
- [552](https://github.com/crypto-org-chain/chain-main/pull/552) NFT module store initialized after upgrade

*May 14, 2021*

## v2.0.0
This pre-release version contains the scope of [ADR-003](https://github.com/crypto-org-chain/chain-main/blob/master/doc/architecture/adr-003.md) for the mainnet upgrade. It also upgrades to the latest version of Tendermint (0.34.10).
*WARNING*: please follow the upgrade instructions described here: https://docs.cronos.org/for-node-hosts/running-nodes/cronos-mainnet/the-v1.2-upgrade-guide-v1.1.-to-v1.2.0

### Breaking changes
- [516](https://github.com/crypto-org-chain/chain-main/pull/516) NFT module added
### Features
- [445](https://github.com/crypto-org-chain/chain-main/pull/445) aggregated tx history query command
- [438](https://github.com/crypto-org-chain/chain-main/pull/438) multi-sign batch command exposed
### Improvements
- [536](https://github.com/crypto-org-chain/chain-main/pull/536) support for Arm64 (Linux and macOS)
- [494](https://github.com/crypto-org-chain/chain-main/pull/494) default timeout_commit adjusted
- [533](https://github.com/crypto-org-chain/chain-main/pull/533) Swagger UI contains chain-main API
### Bug Fixes
- [441](https://github.com/crypto-org-chain/chain-main/pull/441) fix for keyring on Linux

*April 9, 2021*

## v1.2.1
A version based on the upstream release of Cosmos SDK 0.42.4.

*March 26, 2021*

## v1.2.0
A version based on the upstream release of Cosmos SDK 0.42.3.
### Bug Fixes
* [423](https://github.com/crypto-org-chain/chain-main/pull/423) duplicate commands removed

*March 11, 2021*

## v1.1.0
A version based on the upstream release of Cosmos SDK 0.42.1.
### Bug Fixes
* [411](https://github.com/crypto-com/chain-main/pull/411) bank keeper correctly initialized

*March 9, 2021*
## v1.0.1
A version based on the upstream release of Cosmos SDK 0.42.0.
(Note that the SDK 0.42.0 release is nearly identical to the patched SDK fork 0.41.4 that was used in 1.0.0.)

*March 4, 2021*
## v1.0.0
A final initial released version based on a patched fork of Cosmos SDK 0.41.4
(the patch is identical to the 0.8.1 to 0.9.1 releases, i.e. it fixes the bech32 address lookup issue in v0.40/v0.41 SDK releases).

### Breaking changes
* initial modules and custom protobuf were named with "v1"

*February 4, 2021*
## v0.9.1
A version based on a patched fork of Cosmos SDK 0.41.0.

*January 28, 2021*
## v0.9.0
A version based on the release of Cosmos SDK 0.41.0.

*January 20, 2021*
## v0.8.1
A version based on the patched release of Cosmos SDK 0.40.1 that includes security fixes in Tendermint 0.40.3.

*January 11, 2021*
## v0.8.0
A version based on the final release of Cosmos SDK 0.40.
### Improvements
* [347](https://github.com/crypto-com/chain-main/pull/347) keyring options help extended
* [346](https://github.com/crypto-com/chain-main/pull/346) validation of command-line signed integer arguments
* [345](https://github.com/crypto-com/chain-main/pull/345) legacy code removed

*December 17, 2020*
## v0.8.0-rc0 
A version based on rc5 of Cosmos SDK 0.40 release candidate.
### Breaking changes
* many backwards incompatible changes to rc0 of Cosmos SDK 0.40
### Features
* supply querying
* IBC module added
### Improvements
* using upstream Cosmos SDK denomination conversion utilities


*October 14-November 16, 2020*
Early versions based on rc0 of Cosmos SDK 0.40 release candidate.
## v0.7.0-rc* 
### Breaking changes
### Features
### Improvements
### Bug Fixes
