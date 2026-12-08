local default = import 'accounts.jsonnet';
local genesis = import 'genesis.jsonnet';
local validator = import 'validator.jsonnet';

{
  'base-rewards-test': {
    validators: [validator {
      commission_rate: '0.000000000000000000',
    }, validator],
    accounts: default.accounts + default.signers,
    genesis+: genesis {
      app_state+: {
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
