local config = import 'default.jsonnet';

config {
  chaintest+: {
    local memiavl = super.validators[0]['app-config'].memiavl,
    // Both nodes run memiavl: before v9 it hashed the trees v7 and v8 unmounted, so mixed nodes split at v7.
    validators: [validator {
      client_config: { 'broadcast-mode': 'sync' },
    } for validator in [super.validators[0] {
      'app-config'+: {
        // v5 enables versiondb through store.streamers, v6 and later through versiondb.enable.
        versiondb: { enable: true },
      },
    }] + [v { 'app-config'+: { memiavl: memiavl } } for v in super.validators[1:]]],
    genesis+: {
      app_state+: {
        gov: {
          voting_params: {
            // Voting must outlast approve_proposal's pre-vote CLI calls (~6s,
            // more under load); see UPGRADE_HEIGHT_MARGIN in test_upgrade.py.
            voting_period: '20s',
          },
          deposit_params: {
            max_deposit_period: '10s',
            min_deposit: [
              {
                denom: 'basecro',
                amount: '10000000',
              },
            ],
          },
        },
        // The oldest binary's genesis turns IBC transfers off; mainnet has them on.
        transfer: {
          params: {
            send_enabled: true,
            receive_enabled: true,
          },
        },
      },
    },
  },
}
