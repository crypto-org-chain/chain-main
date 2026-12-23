# Reduce a node's disk, CPU, and RAM use

This guide lists the `chain-maind` v9 settings that lower resource use, and what you give up for each one.
All of them are local to your node. None of them changes consensus.

Restart the node after you edit `app.toml` or `config.toml`. Try each change on a node that is not a validator first.

## Choose settings by node type

| Setting | File | Validator | Public RPC | Relayer RPC | Archive |
| --- | --- | --- | --- | --- | --- |
| `indexer` in `[tx_index]` | `config.toml` | `"null"` | `"kv"` | `"kv"` | `"kv"` |
| `index-events` | `app.toml` | not used | only the keys that your users query | `[]` | `[]` |
| `discard_abci_responses` in `[storage]` | `config.toml` | `true` | `true` if no user calls `/block_results` | `false` | `false` |
| `min-retain-blocks` | `app.toml` | `500000` | `500000` | `500000` | `0` |
| `enable` in `[memiavl]` | `app.toml` | `true` | `true` | `true` | `false` |
| `snapshot-interval` in `[memiavl]` | `app.toml` | `10000` | `10000` | `10000` | not used |

## Store less event data

Every mainnet block emits events for validator rewards and commission, even when it has no transactions.
By default the node stores these events twice, in `tx_index.db` and in `state.db`.

| Setting | Estimated saving on mainnet | What stops working |
| --- | --- | --- |
| `index-events` with a list of keys | up to 67 GB per year | searches on any event key that is not in the list |
| `indexer = "null"` | at least the same | `/tx`, `/tx_search`, and `/block_search` |
| `discard_abci_responses = true` | 64 GB per year | `/block_results` and event reindexing |

Write each `index-events` entry as `{eventType}.{attributeKey}`:

```toml
index-events = ["message.sender", "transfer.recipient"]
```

An empty list indexes every event. Lookup by transaction hash and by `tx.height` works with any list.
A search on a key that is not in the list returns an empty result, not an error.

These settings apply to new blocks only. The data that is already on disk stays there.

## Keep fewer old blocks

`min-retain-blocks` deletes old blocks and their stored block results. It does not delete transaction index entries.

- The node always keeps the blocks inside the evidence window, which is 403,200 blocks on mainnet. A smaller non-zero value has the same effect as 403,200.
- Use `500000` to cover the 28-day unbonding period. That is about 29 days at 5.1 seconds per block.
- A node that prunes blocks cannot serve the old ones to RPC users or to peers that sync from genesis.

**Do not turn this on for a node that holds years of blocks.** The node deletes the whole backlog while it commits one block, and it cannot follow the chain until it finishes. Start from state sync instead.

## Switch from IAVL to memiavl

memiavl appends state changes to a log and writes a full snapshot of the state at an interval. IAVL writes tree nodes to a database on every block.
In our test, memiavl used 34% less CPU per block and wrote about half as much to disk, not counting the snapshots.

Check these limits before you switch:

- **State history gets shorter.** memiavl ignores `pruning`. With `snapshot-interval = 10000` and `snapshot-keep-recent = 1`, you can query at least the last 10,000 heights, which is about 14 hours. IAVL keeps 362,880 heights by default. For longer history, use versiondb, which needs a [RocksDB build](../readme.md#rocksdb).
- **The snapshot interval decides the disk saving.** We estimate at least 433 MB per snapshot on mainnet. That is about 433 KB per block at the default interval of 1000, which can cancel the saving, and about 43 KB per block at 10000.
- **A longer interval makes restarts slower.** The node replays the log from the last snapshot when it starts. We did not measure this on mainnet data.
- **State sync snapshots depend on memiavl snapshots.** If you serve state sync, set `snapshot-interval` in `[state-sync]` to a multiple of `snapshot-interval` in `[memiavl]`. At any other height the export fails with `snapshot is not created yet`.

**Do not only set `enable = true` on an existing node.** The node then starts from an empty state and replays every block from genesis.

To convert the state of an existing node, follow these steps. A validator misses blocks while it is stopped, so time the steps on another node first. Add `--home` to each command if you do not use the default directory.

1. Stop the node.
2. Export the current state. The export is a compressed copy in `data/snapshots`, so check your free disk space first:

   ```bash
   chain-maind snapshots export
   ```

3. Read the height and the format of the export:

   ```bash
   chain-maind snapshots list
   ```

4. Edit the `[memiavl]` section of `app.toml`:

   ```toml
   [memiavl]
   enable = true
   snapshot-interval = 10000
   ```

5. Import the state into memiavl, with the height and the format from step 3:

   ```bash
   chain-maind snapshots restore <height> <format>
   ```

6. Move `data/application.db` out of the data directory. memiavl keeps its state in `data/memiavl.db`. The node creates a new, almost empty `application.db` when it starts.
7. Start the node, and check that its height increases.
8. When the node is stable, delete the `application.db` that you moved in step 6. Then delete the export:

   ```bash
   chain-maind snapshots delete <height> <format>
   ```

You can go back to IAVL until you do step 8:

1. Stop the node.
2. Delete the new `data/application.db`.
3. Move the old `application.db` back into the data directory.
4. Set `enable = false` in the `[memiavl]` section.
5. Start the node. It replays the blocks that it received since the export.

## Use less RAM

- **On an IAVL node, set `iavl-cache-size = 200000`.** The default of 781,250 tree nodes applies to each store, and each large store can use about 270 MB. At 200,000 a store uses about 70 MB. A smaller cache reads from disk more often, and we did not measure how much. memiavl ignores this setting.
- **Use a RocksDB build only if you need one.** It reserves up to 1 GiB of block cache and 512 MiB of write buffers for `application.db`. versiondb adds the same amounts again. You cannot change these sizes in the configuration.

Do not switch to memiavl to save RAM. We measured no clear difference.

## Settings that have no effect

`chain-maind` ignores `inter-block-cache`, `block-executor`, `block-stm-workers`, and `block-stm-pre-estimate`.

## How we got the numbers

We ran one validator on macOS with about 100,000 accounts and about 10 transactions per block. Mainnet has more state and fewer transactions, so expect different absolute values. Each result is the median of 5 runs, with the range in parentheses.

| Configuration | Disk writes per block | CPU per block |
| --- | --- | --- |
| Default (IAVL) | 544 KB (500 to 1,052) | 25.3 ms (23.8 to 31.6) |
| memiavl | 250 KB (249 to 251) | 16.7 ms (16.1 to 16.9) |
| memiavl, `indexer = "null"`, `discard_abci_responses = true` | 176 KB (174 to 176) | 15.8 ms (15.3 to 15.9) |

The other numbers are estimates:

- **Event data.** We stored the events of one mainnet block without transactions 5,000 times, then scaled the size to a year of 5.1-second blocks.
- **Snapshot size.** We measured 61.5 MB per snapshot with 100,000 accounts, then scaled it to the 704,000 accounts on mainnet. This counts accounts and balances only.
- **IAVL cache.** We filled one cache with 32-byte keys and 40-byte values, and measured the heap.
