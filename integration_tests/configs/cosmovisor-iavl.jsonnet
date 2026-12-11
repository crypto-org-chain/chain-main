local config = import 'cosmovisor.jsonnet';

config {
  chaintest+: {
    // Hiding app-config leaves every node on the default IAVL store without versiondb.
    validators: [v { 'app-config':: super['app-config'] } for v in super.validators],
  },
}
