# AGENTS.md

Guidance for AI coding agents working in this repository. Keep this file factual and current — it documents *how the project is built and organized*, not task history. Most tools read it natively; Claude Code loads it via `CLAUDE.md`, Gemini CLI via `.gemini/settings.json` and Aider via `.aider.conf.yml`.

## Project

Crypto.org Chain (`chain-main`) — a Cosmos SDK based blockchain. The daemon binary is `chain-maind` (entrypoint `./cmd/chain-maind`).

- Go module: `github.com/crypto-org-chain/chain-main/v8` (Go 1.26.11, per `go.mod`)
- Built on the Cosmos SDK (`cosmossdk.io/*`, `github.com/cosmos/cosmos-sdk`)

### Forked dependencies

`go.mod` `replace` directives pin these to crypto-org-chain forks: cometbft, cosmos-sdk (and `store/v2`), iavl, ibc-go (`github.com/lfdt-ibc/ibc-go/v11`), and cronos-store/memiavl. Read the fork's source, not upstream's, and bump a dependency by changing its `replace` line (the comment above it names the fork branch or tag).

## Layout

- `app/` — application wiring: `app.go`, `ante.go`, `encoding.go`, `genesis.go`, `export.go`, `types.go`, `versiondb.go`, `params/`; upgrade handlers in `upgrades.go` and `upgrades_v9_reserve.go`
- `cmd/chain-maind/` — CLI entrypoint
- `x/` — custom modules: `chainmain`, `legacy` (legacy params codec), `nft`, `nft-transfer`, `supply`, `tieredrewards`
- `proto/` — protobuf definitions
- `third_party/` — git submodules of upstream `cosmos-sdk` and `ibc-go` (each has its own `go.mod`)
- `doc/architecture/` — ADRs; `doc/release-notes/` — per-upgrade release notes (e.g. `v9.md`)
- `integration_tests/` — Python (pytest) integration tests, driven via Nix
- `pystarport/` — local devnet tooling
- `nix/`, `flake.nix`, `default.nix` — Nix build/dev environment

## Build / test / lint commands

Run these from the repo root:

- Build: `make build` (outputs to `build/chain-maind`) or `make install`
- Unit tests: `make test` runs every package with coverage; for one module use `go test ./x/tieredrewards/...`
- Lint: `make lint` runs `golangci-lint run`, `go mod verify`, `flake8` and `nixfmt -c` (all must be installed; `make lint-install` installs golangci-lint via Nix)
- Lint autofix: `make lint-fix` (also runs `black` on `integration_tests/`)
- Vulnerability scan: `make vulncheck` (`govulncheck ./...` over the resolved module graph)
- Regenerate protobufs: `make make-proto` (runs `nix-shell proto.nix`)
- Nix integration tests: `make nix-integration-test*` targets (e.g. `nix-integration-test-all`). Suites are split by pytest marker (`slow`, `ibc`, `gov`, `grpc`, `upgrade`, `upgrade_reserve`, `ledger`, `byzantine`, `solomachine`, `tieredrewards`, `hybrid`, …; see `integration_tests/conftest.py` and `pytest.ini`), and most targets run one marker; plain `nix-integration-test` excludes the marked suites. Run one test with `nix-shell integration_tests/shell.nix --run "pytest -v -k <name>"`.

Integration tests, protobuf generation, `lint-ci` and the Docker images all require Nix.

## Build tags

The Makefile always sets `netgo`, and `ledger` when `LEDGER_ENABLED=true` (the default; requires gcc). `NETWORK=testnet` (default `mainnet`) adds the `testnet` tag to both builds and `make test`. `COSMOS_BUILD_OPTIONS` takes a space-separated list:

- `secp` → `libsecp256k1_sdk`
- `rocksdb` → `rocksdb grocksdb_clean_link` (needs the `rocksdb` pkg-config package; `grocksdb` must match the version in `nix/rocksdb.nix`)
- `badgerdb`, `boltdb` → the tag of the same name; `cleveldb` → `gcc`
- `nostrip` keeps symbols and skips `-trimpath`; `debug` builds with `-gcflags "all=-N -l"`

## Consensus-breaking changes

Code in `x/` and `app/` runs in the state machine and must be deterministic: no ranging over maps to produce state or events, no wall-clock time, no floats, no goroutines.

A change to state, its encoding, or tx/msg validation is consensus-breaking. It needs:

- `!` in the Conventional Commit type (e.g. `fix(x/tieredrewards)!: ...`)
- store migrations in the upgrade handler in `app/upgrades.go` (current plan: `UpgradeV9PlanName`)
- a note in `doc/release-notes/vN.md`
- coverage in the upgrade integration tests (`integration_tests/test_upgrade_vN.py`, marker `upgrade`)

## Conventions

- Go code is linted with `golangci-lint` (config in `.golangci.yml`); Python with flake8 and black (`.flake8`).

## PR titles and changelog

Full rules: [`CONTRIBUTING.md`](./CONTRIBUTING.md#pr-titles). In short:

- PR title (PRs are usually squash-merged, so it becomes the commit on `master`): Conventional Commits, `type(scope): summary`, e.g. `fix(x/tieredrewards): ...`; `!` for consensus- or API-breaking changes; one lowercase imperative sentence stating the intent, no period.
- PR body: the problem, then the solution.
- Changelog: one entry per PR under `## UNRELEASED` in `CHANGELOG.md`, only when users of the chain or binary see a change, at the end of `Improvements` (feat), `Bugfixes` (fix) or `Chores` (deps, ci, chore): `- [#N](https://github.com/crypto-org-chain/chain-main/pull/N) <PR title>.` Don't touch existing entries.

## Go coding style

Follow the [Uber Go Style Guide](https://github.com/uber-go/guide/blob/master/style.md). Formatting is enforced by `gofumpt` (with extra rules) and `gci` import ordering — always run `make lint-fix` before committing. Import groups, in order: standard library, third party, `cosmossdk.io`, then `github.com/cosmos/cosmos-sdk`.

Key guidelines the linters do not fully enforce:

- **Errors**: module errors are registered in `x/<module>/types/errors.go` with `errorsmod.Register` (exported `ErrFoo`; unexported `errFoo` when package-private) and wrapped with `errorsmod.Wrap`/`Wrapf`; other errors are wrapped with `fmt.Errorf("...: %w", err)`. Check with `errors.Is`/`errors.As` (`errorlint` enforces this). Error strings are lowercase and unpunctuated; error types are named `FooError`.
- **Don't panic** in library/module code — return errors. Panic only for truly irrecoverable states (e.g. invariant violations in `app` wiring).
- **Type assertions**: always use the comma-ok form (`v, ok := x.(T)`) to avoid panics.
- **Reduce nesting**: handle errors and special cases early with `return`/`continue`; avoid unnecessary `else` after a `return`.
- **Initialize structs with field names**; omit zero-value fields.
- **Enums** using `iota` start at one (or a sentinel) so the zero value is meaningful.
- **Interfaces**: verify compliance at compile time with `var _ Iface = (*Impl)(nil)` where it adds clarity; pass interfaces by value, not pointer.
- **Naming**: keep initialisms consistent-case (`ID`, `URL`, `RPC`); don't shadow built-ins (`len`, `error`, `min`); prefer clear, short names.
- **Avoid mutable globals and `init()` side effects** — prefer dependency injection via the app/keeper constructors.
- **Copy slices and maps at boundaries** when storing or returning caller-supplied references.
- **Tests**: prefer table-driven tests; use `t.Helper()` in test helpers (`thelper` enforces this).
- **Performance**: prefer `strconv` over `fmt` for conversions; pre-size slices/maps with `make(..., cap)` when the size is known.

## Code comments

Default to no comment. Write one only when the code cannot say it: a non-obvious *why*, an invariant, a consensus/determinism or security constraint, a workaround for an external bug, or a surprising edge case. One or two lines, plain and direct.

- Never restate the code (`// loop over validators`, `// return error`).
- Never narrate the change (`// added for X`, `// moved from Y`, `// now checks Z`); that belongs in the commit message.
- No ticket, PR or review references unless the surrounding code already uses them.
- Only state what you have verified in the code. No guesses about callers, inputs or intent.
- Exported identifiers get a short doc comment starting with the identifier's name (`revive`'s `exported` rule is an error); don't repeat the signature.
- When you change code, fix or remove comments it makes wrong. Otherwise leave existing comments alone.
