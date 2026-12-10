local default = import 'accounts.jsonnet';
local genesis = import 'genesis.jsonnet';
local validator = import 'validator.jsonnet';

{
  keyrotation: {
    // node2 has under 1/3 of the power to restart without halting, and 1cro unstaked for fees.
    validators: [validator, validator, validator { coins: '2cro', staked: '1cro' }],
    accounts: default.accounts,
    genesis+: genesis {
      app_state+: {
        staking+: {
          params+: {
            // Covers the second rotation sent right after the first; each wait for maturity costs this long.
            unbonding_time: '20s',
          },
        },
        tieredrewards: {
          params: {
            // Highest per-block payout the bounds allow (10% at the blocks_per_year floor).
            target_base_rewards_rate: '0.100000000000000000',
            blocks_per_year: '3155760',
          },
        },
      },
    },
  },
}
