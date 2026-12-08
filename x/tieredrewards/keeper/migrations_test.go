package keeper_test

import (
	"github.com/crypto-org-chain/chain-main/v8/x/tieredrewards/keeper"
	"github.com/crypto-org-chain/chain-main/v8/x/tieredrewards/types"

	sdkmath "cosmossdk.io/math"
)

func (s *KeeperSuite) TestMigrate2to3() {
	testCases := []struct {
		name      string
		rate      sdkmath.LegacyDec
		bonusApys []sdkmath.LegacyDec
		wantRate  sdkmath.LegacyDec
		wantApys  []sdkmath.LegacyDec
	}{
		{
			name:      "mainnet values unchanged",
			rate:      sdkmath.LegacyNewDecWithPrec(3, 2),
			bonusApys: []sdkmath.LegacyDec{sdkmath.LegacyNewDecWithPrec(2, 2), sdkmath.LegacyNewDecWithPrec(4, 2), sdkmath.LegacyNewDecWithPrec(7, 2)},
			wantRate:  sdkmath.LegacyNewDecWithPrec(3, 2),
			wantApys:  []sdkmath.LegacyDec{sdkmath.LegacyNewDecWithPrec(2, 2), sdkmath.LegacyNewDecWithPrec(4, 2), sdkmath.LegacyNewDecWithPrec(7, 2)},
		},
		{
			name:      "values above the cap are clamped",
			rate:      sdkmath.LegacyOneDec(),
			bonusApys: []sdkmath.LegacyDec{sdkmath.LegacyNewDecWithPrec(10, 2), sdkmath.LegacyNewDecWithPrec(50, 2), sdkmath.LegacyOneDec()},
			wantRate:  types.MaxRewardsRate(),
			wantApys:  []sdkmath.LegacyDec{types.MaxRewardsRate(), types.MaxRewardsRate(), types.MaxRewardsRate()},
		},
	}
	for _, tc := range testCases {
		s.Run(tc.name, func() {
			s.SetupTest()
			// v2 state: no blocks_per_year, possibly uncapped values written before the cap existed.
			s.Require().NoError(s.keeper.Params.Set(s.ctx, types.Params{TargetBaseRewardsRate: tc.rate}))
			for i, apy := range tc.bonusApys {
				tier := newTestTier(uint32(i + 1))
				tier.BonusApy = apy
				s.Require().NoError(s.keeper.Tiers.Set(s.ctx, tier.Id, tier))
			}

			s.Require().NoError(keeper.NewMigrator(s.keeper).Migrate2to3(s.ctx))

			params, err := s.keeper.Params.Get(s.ctx)
			s.Require().NoError(err)
			s.Require().Equal(types.DefaultBlocksPerYear, params.BlocksPerYear)
			s.Require().True(tc.wantRate.Equal(params.TargetBaseRewardsRate), "rate %s", params.TargetBaseRewardsRate)
			s.Require().NoError(params.Validate())
			for i, want := range tc.wantApys {
				tier, err := s.keeper.GetTier(s.ctx, uint32(i+1))
				s.Require().NoError(err)
				s.Require().True(want.Equal(tier.BonusApy), "tier %d bonus %s", tier.Id, tier.BonusApy)
				s.Require().NoError(tier.Validate())
			}
		})
	}
}
