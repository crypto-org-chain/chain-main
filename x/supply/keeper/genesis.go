package keeper

import (
	"fmt"

	"github.com/crypto-org-chain/chain-main/v8/x/supply/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// InitGenesis initializes the supply module's state from a given genesis state. It
// runs after bank, so the escrow balance can be checked against the burn accounting.
func (k Keeper) InitGenesis(ctx sdk.Context, genState types.GenesisState) error {
	// InitChain does not run ValidateGenesis, and the queries and BeginBlocker rely on a valid schedule.
	if err := genState.Validate(); err != nil {
		return fmt.Errorf("invalid %s genesis: %w", types.ModuleName, err)
	}
	if genState.BurnConfig == nil {
		return nil
	}
	cfg := *genState.BurnConfig

	bondDenom, err := k.stakingKeeper.BondDenom(ctx)
	if err != nil {
		return err
	}
	escrow := k.Escrow(ctx, bondDenom)
	if !escrow.Add(genState.TotalBurned).Equal(cfg.TotalEscrowed()) {
		return fmt.Errorf("escrow %s + total_burned %s must equal prefunded + swept %s",
			escrow, genState.TotalBurned, cfg.TotalEscrowed())
	}

	if err := k.BurnConfig.Set(ctx, cfg); err != nil {
		return err
	}
	if err := k.NextBurnSeq.Set(ctx, genState.NextBurnSeq); err != nil {
		return err
	}
	if err := k.TotalBurned.Set(ctx, genState.TotalBurned); err != nil {
		return err
	}
	for _, r := range genState.BurnRecords {
		if err := k.BurnRecords.Set(ctx, r.Seq, r); err != nil {
			return err
		}
	}
	return nil
}

// ExportGenesis returns the supply module's genesis state.
func (k Keeper) ExportGenesis(ctx sdk.Context) (*types.GenesisState, error) {
	cfg, found, err := k.GetBurnConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		return types.DefaultGenesis(), nil
	}

	nextSeq, err := k.NextBurnSeq.Get(ctx)
	if err != nil {
		return nil, err
	}
	totalBurned, err := k.GetTotalBurned(ctx)
	if err != nil {
		return nil, err
	}
	var records []types.BurnRecord
	err = k.BurnRecords.Walk(ctx, nil, func(_ uint32, r types.BurnRecord) (bool, error) {
		records = append(records, r)
		return false, nil
	})
	if err != nil {
		return nil, err
	}

	return &types.GenesisState{
		BurnConfig:  &cfg,
		NextBurnSeq: nextSeq,
		TotalBurned: totalBurned,
		BurnRecords: records,
	}, nil
}
