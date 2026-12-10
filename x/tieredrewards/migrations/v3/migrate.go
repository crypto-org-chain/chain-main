package v3

import (
	"context"
	"fmt"

	"github.com/crypto-org-chain/chain-main/v8/x/tieredrewards/types"

	"cosmossdk.io/collections"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Migrate sets blocks_per_year, which used to be read from x/mint, and lowers
// target_base_rewards_rate and tier bonus_apy values above types.MaxRewardsRate to
// that cap so that genesis validation keeps passing. Accrued bonus is not settled
// before a clamp; only local test chains have values above the cap.
func Migrate(
	ctx context.Context,
	params collections.Item[types.Params],
	tiers collections.Map[uint32, types.Tier],
) error {
	logger := sdk.UnwrapSDKContext(ctx).Logger()
	maxRate := types.MaxRewardsRate()

	p, err := params.Get(ctx)
	if err != nil {
		return fmt.Errorf("get params: %w", err)
	}
	p.BlocksPerYear = types.DefaultBlocksPerYear
	if p.TargetBaseRewardsRate.GT(maxRate) {
		logger.Info("v9 migration: clamping target_base_rewards_rate", "from", p.TargetBaseRewardsRate, "to", maxRate)
		p.TargetBaseRewardsRate = maxRate
	}
	if err := params.Set(ctx, p); err != nil {
		return fmt.Errorf("set params: %w", err)
	}

	var clamped []types.Tier
	err = tiers.Walk(ctx, nil, func(_ uint32, tier types.Tier) (bool, error) {
		if tier.BonusApy.GT(maxRate) {
			clamped = append(clamped, tier)
		}
		return false, nil
	})
	if err != nil {
		return fmt.Errorf("walk tiers: %w", err)
	}
	for _, tier := range clamped {
		logger.Info("v9 migration: clamping tier bonus_apy", "tier", tier.Id, "from", tier.BonusApy, "to", maxRate)
		tier.BonusApy = maxRate
		if err := tiers.Set(ctx, tier.Id, tier); err != nil {
			return fmt.Errorf("set tier %d: %w", tier.Id, err)
		}
	}
	return nil
}
