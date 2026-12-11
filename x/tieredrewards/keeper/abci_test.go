package keeper_test

import (
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/gogoproto/proto"
	"github.com/crypto-org-chain/chain-main/v8/testutil"
	"github.com/crypto-org-chain/chain-main/v8/x/tieredrewards/types"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// ctxWithVoteInfos sets the vote infos for the context
func (s *KeeperSuite) ctxWithVoteInfos() sdk.Context {
	s.T().Helper()
	vals, err := s.app.StakingKeeper.GetBondedValidatorsByPower(s.ctx)
	s.Require().NoError(err)
	s.Require().NotEmpty(vals)

	var voteInfos []abci.VoteInfo
	for _, val := range vals {
		consAddr, err := val.GetConsAddr()
		s.Require().NoError(err)
		voteInfos = append(voteInfos, abci.VoteInfo{
			Validator: abci.Validator{
				Address: consAddr,
				Power:   val.GetConsensusPower(s.app.StakingKeeper.PowerReduction(s.ctx)),
			},
		})
	}
	return s.ctx.WithVoteInfos(voteInfos)
}

// drainFeeCollector moves all fee collector funds to a random address.
func (s *KeeperSuite) drainFeeCollector() {
	s.T().Helper()
	feeCollectorAddr := s.app.AccountKeeper.GetModuleAccount(s.ctx, authtypes.FeeCollectorName).GetAddress()
	feeBalance := s.app.BankKeeper.GetAllBalances(s.ctx, feeCollectorAddr)
	if feeBalance.IsAllPositive() {
		randomAddr := sdk.AccAddress([]byte("random_addr_for_test"))
		err := s.app.BankKeeper.SendCoins(s.ctx, feeCollectorAddr, randomAddr, feeBalance)
		s.Require().NoError(err)
	}
}

// rateTestStake is delegated so that the highest valid rate gives a per-block target of
// about 3.17M basecro: 1e14 × 10% / 3,155,760.
var rateTestStake = sdkmath.NewInt(100_000_000_000_000)

// setMaxRate sets the highest rate validation allows (10% at the blocks_per_year floor)
// and bonds enough stake for the per-block target to be meaningful.
func (s *KeeperSuite) setMaxRate() types.Params {
	s.T().Helper()
	params := types.NewParams(types.MaxRewardsRate(), types.MinBlocksPerYear)
	s.Require().NoError(s.keeper.SetParams(s.ctx, params))

	vals, err := s.app.StakingKeeper.GetBondedValidatorsByPower(s.ctx)
	s.Require().NoError(err)
	s.Require().NotEmpty(vals)
	delegator := sdk.AccAddress("rate_test_delegator_")
	s.Require().NoError(testutil.FundAccount(s.ctx, s.app.BankKeeper, delegator, sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, rateTestStake))))
	_, err = s.app.StakingKeeper.Delegate(s.ctx, delegator, rateTestStake, stakingtypes.Unbonded, vals[0], true)
	s.Require().NoError(err)
	return params
}

// TestBeginBlocker_ZeroRate verifies that with a zero rate, no top-up occurs.
func (s *KeeperSuite) TestBeginBlocker_ZeroRate() {
	params := types.NewParams(sdkmath.LegacyZeroDec(), types.DefaultBlocksPerYear)
	err := s.keeper.SetParams(s.ctx, params)
	s.Require().NoError(err)

	poolAddr := s.app.AccountKeeper.GetModuleAddress(types.RewardsPoolName)
	poolBefore := s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom)

	err = s.keeper.BeginBlocker(s.ctx)
	s.Require().NoError(err)

	poolAfter := s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom)
	s.Require().Equal(poolBefore.Amount, poolAfter.Amount)
}

// TestBeginBlocker_EmptyPool verifies that an empty pool pays nothing, reports the
// shortfall and does not fail the block.
func (s *KeeperSuite) TestBeginBlocker_EmptyPool() {
	s.ctx = s.ctxWithVoteInfos()
	s.setMaxRate()
	s.drainFeeCollector()
	poolAddr := s.app.AccountKeeper.GetModuleAddress(types.RewardsPoolName)
	s.Require().True(s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom).IsZero())

	ctx := s.ctx.WithEventManager(sdk.NewEventManager())
	s.Require().NoError(s.keeper.BeginBlocker(ctx))

	s.Require().True(s.app.BankKeeper.GetBalance(ctx, poolAddr, sdk.DefaultBondDenom).IsZero())
	shortfalls := s.typedEvents(ctx, proto.MessageName(&types.EventBaseRewardsShortfall{}))
	s.Require().Len(shortfalls, 1)
	ev, ok := shortfalls[0].(*types.EventBaseRewardsShortfall)
	s.Require().True(ok)
	s.Require().Equal(s.expectedTopUpTarget(), ev.Target.Amount)
	s.Require().True(ev.Target.Amount.IsPositive())
	s.Require().True(ev.Paid.IsZero())
	s.Require().Empty(s.typedEvents(ctx, proto.MessageName(&types.EventBaseRewardsTopUp{})))
}

// TestBeginBlocker_TopUpFromPool verifies that the pool is drained
// by the exact shortfall amount when there's a shortfall.
func (s *KeeperSuite) TestBeginBlocker_TopUpFromPool() {
	s.ctx = s.ctxWithVoteInfos()
	params := s.setMaxRate()

	// Clear the fee collector so there's a guaranteed shortfall
	feeCollectorAddr := s.app.AccountKeeper.GetModuleAccount(s.ctx, authtypes.FeeCollectorName).GetAddress()
	feeBalance := s.app.BankKeeper.GetAllBalances(s.ctx, feeCollectorAddr)
	err := s.app.BankKeeper.SendCoinsFromModuleToModule(s.ctx, authtypes.FeeCollectorName, types.RewardsPoolName, feeBalance)
	s.Require().NoError(err)

	// Calculate expected shortfall (fee collector is 0, so full target is the shortfall)
	totalBonded, err := s.app.StakingKeeper.TotalValidatorPower(s.ctx)
	s.Require().NoError(err)
	expectedShortfall := sdkmath.LegacyNewDecFromInt(totalBonded).
		Mul(params.TargetBaseRewardsRate).
		Quo(sdkmath.LegacyNewDec(int64(params.BlocksPerYear))).
		TruncateInt()

	s.fundRewardsPool(expectedShortfall.MulRaw(10), sdk.DefaultBondDenom)
	poolAddr := s.app.AccountKeeper.GetModuleAddress(types.RewardsPoolName)
	poolBefore := s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom)
	s.Require().True(poolBefore.Amount.GTE(expectedShortfall),
		"test assumption: pool must have enough to cover shortfall; pool=%s shortfall=%s",
		poolBefore.Amount, expectedShortfall)
	distrAddr := s.app.AccountKeeper.GetModuleAccount(s.ctx, distrtypes.ModuleName).GetAddress()
	distrBefore := s.app.BankKeeper.GetBalance(s.ctx, distrAddr, sdk.DefaultBondDenom)

	err = s.keeper.BeginBlocker(s.ctx)
	s.Require().NoError(err)

	poolAfter := s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom)
	distrAfter := s.app.BankKeeper.GetBalance(s.ctx, distrAddr, sdk.DefaultBondDenom)
	drained := poolBefore.Amount.Sub(poolAfter.Amount)
	distrReceived := distrAfter.Amount.Sub(distrBefore.Amount)
	s.Require().Equal(expectedShortfall, drained, "pool should be drained by exact shortfall amount")
	s.Require().Equal(expectedShortfall, distrReceived, "distribution module should receive the exact shortfall amount")
}

// TestBeginBlocker_InsufficientPool verifies that when the pool has some
// but not enough funds, it drains what's available.
func (s *KeeperSuite) TestBeginBlocker_InsufficientPool() {
	s.ctx = s.ctxWithVoteInfos()
	s.setMaxRate()
	s.drainFeeCollector()

	// Fund pool with a small amount that is less than the shortfall
	smallAmount := sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, sdkmath.NewInt(1)))
	err := testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, types.RewardsPoolName, smallAmount)
	s.Require().NoError(err)

	poolAddr := s.app.AccountKeeper.GetModuleAddress(types.RewardsPoolName)
	distrAddr := s.app.AccountKeeper.GetModuleAccount(s.ctx, distrtypes.ModuleName).GetAddress()
	distrBefore := s.app.BankKeeper.GetBalance(s.ctx, distrAddr, sdk.DefaultBondDenom)

	err = s.keeper.BeginBlocker(s.ctx)
	s.Require().NoError(err)

	poolAfter := s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom)
	distrAfter := s.app.BankKeeper.GetBalance(s.ctx, distrAddr, sdk.DefaultBondDenom)
	distrReceived := distrAfter.Amount.Sub(distrBefore.Amount)
	s.Require().True(poolAfter.Amount.IsZero(), "pool should be fully drained when insufficient")
	s.Require().Equal(sdkmath.NewInt(1), distrReceived, "distribution module should receive the entire pool balance")
}

// TestBeginBlocker_FeeCollectorSufficient verifies that no top-up occurs
// when the fee collector already has enough to cover the target.
func (s *KeeperSuite) TestBeginBlocker_FeeCollectorSufficient() {
	s.ctx = s.ctxWithVoteInfos()
	s.setMaxRate()

	// Fund the pool so we can verify it stays untouched
	poolFund := sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, sdkmath.NewInt(1_000_000_000)))
	err := testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, types.RewardsPoolName, poolFund)
	s.Require().NoError(err)

	// Fees covering twice the per-block target, even after community tax.
	fees := s.expectedTopUpTarget().MulRaw(4)
	s.Require().NoError(testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, authtypes.FeeCollectorName, sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, fees))))

	poolAddr := s.app.AccountKeeper.GetModuleAddress(types.RewardsPoolName)
	poolBefore := s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom)

	err = s.keeper.BeginBlocker(s.ctx)
	s.Require().NoError(err)

	poolAfter := s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom)
	s.Require().Equal(poolBefore.Amount, poolAfter.Amount, "pool should be untouched when fee collector is sufficient")
}

// TestBeginBlocker_BlocksPerYearZero verifies that BeginBlocker returns nil without
// panicking if blocks_per_year is zero in state, which validation otherwise forbids.
func (s *KeeperSuite) TestBeginBlocker_BlocksPerYearZero() {
	params := types.NewParams(sdkmath.LegacyNewDecWithPrec(3, 2), 0)
	s.Require().NoError(s.keeper.Params.Set(s.ctx, params))

	err := s.keeper.BeginBlocker(s.ctx)
	s.Require().NoError(err)
}

// TestBeginBlocker_DustGoesToLastValidator verifies that power-fraction truncation
// dust is allocated to the last validator so the full top-up amount is distributed
// without leaving untracked coins in the distribution module.
func (s *KeeperSuite) TestBeginBlocker_DustGoesToLastValidator() {
	vals, err := s.app.StakingKeeper.GetBondedValidatorsByPower(s.ctx)
	s.Require().NoError(err)
	s.Require().NotEmpty(vals)

	firstConsAddr, err := vals[0].GetConsAddr()
	s.Require().NoError(err)
	secondValAddr, _ := s.createSecondValidator()
	secondVal, err := s.app.StakingKeeper.GetValidator(s.ctx, secondValAddr)
	s.Require().NoError(err)
	secondConsAddr, err := secondVal.GetConsAddr()
	s.Require().NoError(err)

	// Simulate two validators with power 1 and 6 (total 7).
	// Validator 0 gets 1/7 of rewards — this truncates and produces dust.
	// Validator 1 (last) receives the remainder including the dust.
	totalPower := int64(7)
	s.ctx = s.ctx.WithVoteInfos([]abci.VoteInfo{
		{Validator: abci.Validator{Address: firstConsAddr, Power: 1}},
		{Validator: abci.Validator{Address: secondConsAddr, Power: 6}},
	})

	s.setMaxRate()
	s.drainFeeCollector()

	poolFund := sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, sdkmath.NewInt(1_000_000_000)))
	err = testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, types.RewardsPoolName, poolFund)
	s.Require().NoError(err)

	// Compute the shortfall (= topUp amount) and verify it's not divisible by total power, so dust will exist
	totalBonded, err := s.app.StakingKeeper.TotalValidatorPower(s.ctx)
	s.Require().NoError(err)
	params, err := s.keeper.Params.Get(s.ctx)
	s.Require().NoError(err)
	topUpAmount := sdkmath.LegacyNewDecFromInt(totalBonded).
		Mul(params.TargetBaseRewardsRate).
		Quo(sdkmath.LegacyNewDec(int64(params.BlocksPerYear))).
		TruncateInt()
	s.Require().False(topUpAmount.ModRaw(totalPower).IsZero(),
		"test assumption: topUp amount (%s) must not be divisible by %d to produce dust", topUpAmount, totalPower)

	firstValAddr := sdk.MustValAddressFromBech32(vals[0].OperatorAddress)
	firstOutstandingBefore, err := s.app.DistrKeeper.GetValidatorOutstandingRewardsCoins(s.ctx, firstValAddr)
	s.Require().NoError(err)
	secondOutstandingBefore, err := s.app.DistrKeeper.GetValidatorOutstandingRewardsCoins(s.ctx, secondValAddr)
	s.Require().NoError(err)

	poolAddr := s.app.AccountKeeper.GetModuleAddress(types.RewardsPoolName)
	poolBefore := s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom)
	distrAddr := s.app.AccountKeeper.GetModuleAccount(s.ctx, distrtypes.ModuleName).GetAddress()
	distrBefore := s.app.BankKeeper.GetBalance(s.ctx, distrAddr, sdk.DefaultBondDenom)

	err = s.keeper.BeginBlocker(s.ctx)
	s.Require().NoError(err)

	poolAfter := s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom)
	distrAfter := s.app.BankKeeper.GetBalance(s.ctx, distrAddr, sdk.DefaultBondDenom)

	drained := poolBefore.Amount.Sub(poolAfter.Amount)
	distrReceived := distrAfter.Amount.Sub(distrBefore.Amount)

	s.Require().True(drained.IsPositive(), "pool should be drained")
	s.Require().Equal(drained, distrReceived,
		"distribution module must receive the full top-up amount (no dust lost); drained=%s received=%s",
		drained, distrReceived)

	firstOutstandingAfter, err := s.app.DistrKeeper.GetValidatorOutstandingRewardsCoins(s.ctx, firstValAddr)
	s.Require().NoError(err)
	secondOutstandingAfter, err := s.app.DistrKeeper.GetValidatorOutstandingRewardsCoins(s.ctx, secondValAddr)
	s.Require().NoError(err)

	firstAllocated := firstOutstandingAfter.Sub(firstOutstandingBefore)
	secondAllocated := secondOutstandingAfter.Sub(secondOutstandingBefore)

	topUpDec := sdk.NewDecCoins(sdk.NewDecCoin(sdk.DefaultBondDenom, drained))
	firstExpected := topUpDec.MulDecTruncate(sdkmath.LegacyNewDec(1).QuoTruncate(sdkmath.LegacyNewDec(totalPower)))
	secondExpected := topUpDec.Sub(firstExpected)

	s.Require().True(firstAllocated.Equal(firstExpected),
		"first validator should receive truncated 1/%d share; got=%s want=%s",
		totalPower, firstAllocated, firstExpected,
	)
	s.Require().True(secondAllocated.Equal(secondExpected),
		"last validator should receive the full remainder; got=%s want=%s",
		secondAllocated, secondExpected,
	)
}

func (s *KeeperSuite) typedEvents(ctx sdk.Context, eventType string) []proto.Message {
	s.T().Helper()
	var out []proto.Message
	for _, ev := range ctx.EventManager().Events() {
		if ev.Type != eventType {
			continue
		}
		msg, err := sdk.ParseTypedEvent(abci.Event(ev))
		s.Require().NoError(err)
		out = append(out, msg)
	}
	return out
}

func (s *KeeperSuite) expectedTopUpTarget() sdkmath.Int {
	s.T().Helper()
	params, err := s.keeper.Params.Get(s.ctx)
	s.Require().NoError(err)
	totalBonded, err := s.app.StakingKeeper.TotalValidatorPower(s.ctx)
	s.Require().NoError(err)
	return sdkmath.LegacyNewDecFromInt(totalBonded).
		Mul(params.TargetBaseRewardsRate).
		Quo(sdkmath.LegacyNewDec(int64(params.BlocksPerYear))).
		TruncateInt()
}

// TestBeginBlocker_ShortfallEvents covers a full, a short and an empty pool, and
// payments resuming after a plain refill.
func (s *KeeperSuite) TestBeginBlocker_ShortfallEvents() {
	shortfallType := proto.MessageName(&types.EventBaseRewardsShortfall{})
	topUpType := proto.MessageName(&types.EventBaseRewardsTopUp{})
	poolAddr := s.app.AccountKeeper.GetModuleAddress(types.RewardsPoolName)

	s.ctx = s.ctxWithVoteInfos()
	s.setMaxRate()
	s.drainFeeCollector()
	target := s.expectedTopUpTarget()
	s.Require().True(target.GT(sdkmath.OneInt()))
	bond := func(amt sdkmath.Int) sdk.Coin { return sdk.NewCoin(sdk.DefaultBondDenom, amt) }

	poolBalance := s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom).Amount
	if poolBalance.IsPositive() {
		s.Require().NoError(s.app.BankKeeper.SendCoinsFromModuleToModule(s.ctx, types.RewardsPoolName, distrtypes.ModuleName, sdk.NewCoins(bond(poolBalance))))
	}

	// Empty pool: nothing paid, a shortfall event with paid zero, no top-up event.
	ctx := s.ctx.WithEventManager(sdk.NewEventManager())
	s.Require().NoError(s.keeper.BeginBlocker(ctx))
	shortfalls := s.typedEvents(ctx, shortfallType)
	s.Require().Len(shortfalls, 1)
	s.Require().Equal(&types.EventBaseRewardsShortfall{
		Target: bond(target), FeePortion: bond(sdkmath.ZeroInt()), Paid: bond(sdkmath.ZeroInt()), PoolBalance: bond(sdkmath.ZeroInt()),
	}, shortfalls[0])
	s.Require().Empty(s.typedEvents(ctx, topUpType))

	// Short pool: pays what is there, emits both events.
	short := target.QuoRaw(2)
	s.Require().NoError(testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, types.RewardsPoolName, sdk.NewCoins(bond(short))))
	ctx = s.ctx.WithEventManager(sdk.NewEventManager())
	s.Require().NoError(s.keeper.BeginBlocker(ctx))
	shortfalls = s.typedEvents(ctx, shortfallType)
	s.Require().Len(shortfalls, 1)
	s.Require().Equal(&types.EventBaseRewardsShortfall{
		Target: bond(target), FeePortion: bond(sdkmath.ZeroInt()), Paid: bond(short), PoolBalance: bond(short),
	}, shortfalls[0])
	topUps := s.typedEvents(ctx, topUpType)
	s.Require().Len(topUps, 1)
	s.Require().Equal(&types.EventBaseRewardsTopUp{
		TopUp: bond(short), Target: bond(target), FeePortion: bond(sdkmath.ZeroInt()), PoolBalanceAfter: bond(sdkmath.ZeroInt()),
	}, topUps[0])

	// Refill with a plain transfer: full payment resumes and no shortfall is emitted.
	refill := target.MulRaw(3)
	funder := testutil.FaucetAddress()
	s.Require().NoError(s.app.BankKeeper.SendCoins(s.ctx, funder, poolAddr, sdk.NewCoins(bond(refill))))
	ctx = s.ctx.WithEventManager(sdk.NewEventManager())
	s.Require().NoError(s.keeper.BeginBlocker(ctx))
	s.Require().Empty(s.typedEvents(ctx, shortfallType))
	topUps = s.typedEvents(ctx, topUpType)
	s.Require().Len(topUps, 1)
	s.Require().Equal(&types.EventBaseRewardsTopUp{
		TopUp: bond(target), Target: bond(target), FeePortion: bond(sdkmath.ZeroInt()), PoolBalanceAfter: bond(refill.Sub(target)),
	}, topUps[0])
	s.Require().Equal(refill.Sub(target), s.app.BankKeeper.GetBalance(s.ctx, poolAddr, sdk.DefaultBondDenom).Amount)
}

// TestBeginBlocker_FeePortionReducesTopUp checks the per-block amount is the target
// minus the fee portion after community tax.
func (s *KeeperSuite) TestBeginBlocker_FeePortionReducesTopUp() {
	s.ctx = s.ctxWithVoteInfos()
	s.setMaxRate()
	s.drainFeeCollector()
	target := s.expectedTopUpTarget()
	bond := func(amt sdkmath.Int) sdk.Coin { return sdk.NewCoin(sdk.DefaultBondDenom, amt) }

	s.Require().NoError(testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, types.RewardsPoolName, sdk.NewCoins(bond(target.MulRaw(2)))))
	fees := target.QuoRaw(4)
	s.Require().NoError(testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, authtypes.FeeCollectorName, sdk.NewCoins(bond(fees))))
	communityTax, err := s.app.DistrKeeper.GetCommunityTax(s.ctx)
	s.Require().NoError(err)
	feePortion := sdkmath.LegacyNewDecFromInt(fees).MulTruncate(sdkmath.LegacyOneDec().Sub(communityTax)).TruncateInt()

	ctx := s.ctx.WithEventManager(sdk.NewEventManager())
	s.Require().NoError(s.keeper.BeginBlocker(ctx))
	topUps := s.typedEvents(ctx, proto.MessageName(&types.EventBaseRewardsTopUp{}))
	s.Require().Len(topUps, 1)
	ev, ok := topUps[0].(*types.EventBaseRewardsTopUp)
	s.Require().True(ok)
	s.Require().Equal(bond(feePortion), ev.FeePortion)
	s.Require().True(ev.TopUp.Amount.Sub(target.Sub(feePortion)).Abs().LTE(sdkmath.OneInt()),
		"top-up %s, want target %s minus fee portion %s", ev.TopUp.Amount, target, feePortion)
}

// TestBeginBlocker_ShortfallWithFees checks the shortfall event reads like the top-up
// event: the unpaid amount is target - fee_portion - paid.
func (s *KeeperSuite) TestBeginBlocker_ShortfallWithFees() {
	s.ctx = s.ctxWithVoteInfos()
	s.setMaxRate()
	s.drainFeeCollector()
	target := s.expectedTopUpTarget()
	fees := target.QuoRaw(2)
	s.Require().NoError(testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, authtypes.FeeCollectorName, sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, fees))))
	communityTax, err := s.app.DistrKeeper.GetCommunityTax(s.ctx)
	s.Require().NoError(err)
	feePortion := sdkmath.LegacyNewDecFromInt(fees).MulTruncate(sdkmath.LegacyOneDec().Sub(communityTax)).TruncateInt()

	ctx := s.ctx.WithEventManager(sdk.NewEventManager())
	s.Require().NoError(s.keeper.BeginBlocker(ctx))
	shortfalls := s.typedEvents(ctx, proto.MessageName(&types.EventBaseRewardsShortfall{}))
	s.Require().Len(shortfalls, 1)
	ev, ok := shortfalls[0].(*types.EventBaseRewardsShortfall)
	s.Require().True(ok)
	s.Require().Equal(target, ev.Target.Amount)
	s.Require().Equal(feePortion, ev.FeePortion.Amount)
	s.Require().True(ev.Paid.IsZero())
	unpaid := ev.Target.Amount.Sub(ev.FeePortion.Amount).Sub(ev.Paid.Amount)
	s.Require().True(unpaid.IsPositive())
}
