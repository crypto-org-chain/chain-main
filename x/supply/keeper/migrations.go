package keeper

import (
	"github.com/crypto-org-chain/chain-main/v8/x/supply/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Migrator handles in-place store migrations of x/supply.
type Migrator struct {
	keeper Keeper
}

// NewMigrator returns a new Migrator.
func NewMigrator(k Keeper) Migrator {
	return Migrator{keeper: k}
}

// Migrate1to2 deletes the vesting account list that backed the removed LiquidSupply
// query. Burn state is seeded by the upgrade handler, not here.
func (m Migrator) Migrate1to2(ctx sdk.Context) error {
	return m.keeper.storeService.OpenKVStore(ctx).Delete(types.VestingAccountsKey)
}
