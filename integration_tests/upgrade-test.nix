# from = "v8" starts the chain on v8.0.1 and upgrades straight to v9.
{
  from ? "v5",
}:
let
  pkgs = import ../nix { };
  fetchFlake =
    repo: rev:
    (pkgs.flake-compat {
      src = {
        outPath = builtins.fetchTarball "https://github.com/${repo}/archive/${rev}.tar.gz";
        inherit rev;
        shortRev = builtins.substring 0 7 rev;
      };
    }).defaultNix;
  # v5.0.0 — genesis. Earliest version whose Go toolchain (1.22) runs on modern
  # macOS; v4.2.0 (Go 1.19) aborts under dyld (missing LC_UUID), and v1/v2/v3
  # have no flake, so all of them are excluded from the local upgrade chain.
  v5 = (fetchFlake "crypto-org-chain/chain-main" "246ba80c2f0c7e11a0a7b483a349d177ffeb0a9d").default;
  # v6.0.4; earlier v6 releases panic at startup when versiondb is enabled.
  v6_0_4 =
    (fetchFlake "crypto-org-chain/chain-main" "8777f41db165f9bb45a75a4b169848a8769a1f9b").default;
  # v7.2.0
  v7_2 =
    (fetchFlake "crypto-org-chain/chain-main" "ee286fd84c4d43d7452bc366f27dc464cadb164a").default;
  # v8.0.1
  v8_0_1 =
    (fetchFlake "crypto-org-chain/chain-main" "cfdc54570b2976fc4fe3206386b9d2c92c827a6d").default;
  current = pkgs.callPackage ../. { };
in

pkgs.linkFarm "upgrade-test-package" (
  if from == "v8" then
    [
      {
        name = "genesis";
        path = v8_0_1;
      }
      {
        name = "v9";
        path = current;
      }
    ]
  else
    [
      {
        name = "genesis";
        path = v5;
      }
      {
        name = "v6.0.0";
        path = v6_0_4;
      }
      {
        name = "v7";
        path = v7_2;
      }
      {
        name = "v8";
        path = v8_0_1;
      }
      {
        name = "v9";
        path = current;
      }
    ]
)
