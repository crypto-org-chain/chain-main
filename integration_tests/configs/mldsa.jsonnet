local default = import 'accounts.jsonnet';
local genesis = import 'genesis.jsonnet';
local validator = import 'validator.jsonnet';

local small = validator { staked: '5cro' };

{
  mldsa: {
    // Power 10/5/5/5: node0 plus any single small validator stays short of 2/3,
    // so with node1 stopped every block needs node2's vote.
    validators: [validator, small, small, small],
    accounts: default.accounts,
    genesis: genesis {
      app_state+: {
        gov+: {
          params+: {
            // votes from four nodes can outlast the default 10s on slow machines
            voting_period: '20s',
          },
        },
      },
    },
  },
}
