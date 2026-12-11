package keeper

import (
	v3 "github.com/crypto-org-chain/chain-main/v8/x/tieredrewards/migrations/v3"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

type Migrator struct {
	keeper Keeper
}

func NewMigrator(k Keeper) Migrator {
	return Migrator{keeper: k}
}

func (m Migrator) Migrate2to3(ctx sdk.Context) error {
	return v3.Migrate(ctx, m.keeper.Params, m.keeper.Tiers)
}
