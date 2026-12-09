local default = import 'default.jsonnet';

// Starts on the v8 binary (upgrade-test.nix with from = "v8") under the chaintest
// chain-id, whose ReserveBurnSpecs entry burns 40 × 100 CRO, one every 10s.
default {
  chaintest+: {
    local memiavl = super.validators[0]['app-config'].memiavl,
    // A large stake keeps the per-block base reward far above integer truncation.
    // node0 serves the historical queries the tests make across the upgrade height.
    validators: [v {
      coins: '1000100cro',
      staked: '1000000cro',
      client_config: { 'broadcast-mode': 'sync' },
      'app-config'+: { memiavl: memiavl },
    } for v in [super.validators[0] {
      'app-config'+: { versiondb: { enable: true } },
    }] + super.validators[1:]],
    // signer1 funds the scaled reserve (5,600 CRO), the prefund and the tier positions.
    accounts: [
      a + (if a.name == 'signer1' then { coins: '100000cro' } else {})
      for a in super.accounts
    ],
    genesis+: {
      app_state+: {
        gov+: {
          params+: {
            // Voting must outlast approve_proposal's pre-vote CLI calls.
            voting_period: '20s',
          },
        },
        tieredrewards: {
          params: {
            target_base_rewards_rate: '0.030000000000000000',
          },
          tiers: [
            {
              id: 1,
              exit_duration: '5s',
              bonus_apy: '0.040000000000000000',
              // 1,000 CRO, so a few minutes of 4% bonus is well above zero basecro.
              min_lock_amount: '100000000000',
              close_only: false,
            },
          ],
          next_position_id: '1',
        },
      },
    },
  },
}
