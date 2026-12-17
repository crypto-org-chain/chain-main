package app_test

import (
	"context"
	"errors"
	"time"

	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/cosmos/gogoproto/proto"
	"github.com/crypto-org-chain/chain-main/v8/app"
	"github.com/crypto-org-chain/chain-main/v8/testutil"
	supplytypes "github.com/crypto-org-chain/chain-main/v8/x/supply/types"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/bech32"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
)

const chaintestID = "chaintest"

func (suite *AppTestSuite) chaintestSpec() app.ReserveBurnSpec {
	spec, ok := app.ReserveBurnSpecs()[chaintestID]
	suite.Require().True(ok)
	return spec
}

func (suite *AppTestSuite) chaintestReserve() sdk.AccAddress {
	_, bz, err := bech32.DecodeAndConvert(suite.chaintestSpec().ReserveAddress)
	suite.Require().NoError(err)
	return bz
}

func (suite *AppTestSuite) bond(amt math.Int) sdk.Coins {
	return sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, amt))
}

// setPeriodicReserve turns the chaintest reserve into a v5-style periodic vesting account
// holding `periods` tranches of `tranche`, of which `vested` have vested, plus `spendable`.
func (suite *AppTestSuite) setPeriodicReserve(tranche math.Int, periods, vested int, spendable math.Int) {
	addr := suite.chaintestReserve()
	original := tranche.MulRaw(int64(periods))
	suite.Require().NoError(testutil.FundAccount(suite.ctx, suite.app.BankKeeper, addr, suite.bond(original.Add(spendable))))

	const periodLength = int64(100)
	vestingPeriods := make(vestingtypes.Periods, periods)
	for i := range vestingPeriods {
		vestingPeriods[i] = vestingtypes.Period{Length: periodLength, Amount: suite.bond(tranche)}
	}
	start := suite.ctx.BlockTime().Unix() - int64(vested)*periodLength - periodLength/2
	base, ok := suite.app.AccountKeeper.GetAccount(suite.ctx, addr).(*authtypes.BaseAccount)
	suite.Require().True(ok)
	pva, err := vestingtypes.NewPeriodicVestingAccount(base, suite.bond(original), start, vestingPeriods)
	suite.Require().NoError(err)
	suite.app.AccountKeeper.SetAccount(suite.ctx, pva)
}

// prefundEscrow sends coins to the future reserve_burn address the way a pre-upgrade MsgSend
// does: it leaves a plain (or vesting) account there, which the handler must convert.
func (suite *AppTestSuite) prefundEscrow(amt math.Int, asVesting bool) {
	escrow := authtypes.NewModuleAddress(supplytypes.ReserveBurnAccount)
	suite.app.AccountKeeper.SetAccount(suite.ctx, suite.app.AccountKeeper.NewAccountWithAddress(suite.ctx, escrow))
	if !amt.IsPositive() {
		return
	}
	suite.Require().NoError(suite.app.BankKeeper.SendCoins(suite.ctx, testutil.FaucetAddress(), escrow, suite.bond(amt)))
	if !asVesting {
		return
	}
	// A squatter can also leave a vesting account there; its coins are locked until converted.
	base, ok := suite.app.AccountKeeper.GetAccount(suite.ctx, escrow).(*authtypes.BaseAccount)
	suite.Require().True(ok)
	bva, err := vestingtypes.NewBaseVestingAccount(base, suite.bond(amt), suite.ctx.BlockTime().Unix()+1000)
	suite.Require().NoError(err)
	suite.app.AccountKeeper.SetAccount(suite.ctx, vestingtypes.NewContinuousVestingAccountRaw(bva, suite.ctx.BlockTime().Unix()))
}

func (suite *AppTestSuite) effectiveSupply() math.Int {
	effective, _, _ := suite.app.SupplyKeeper.EffectiveSupply(suite.ctx, sdk.DefaultBondDenom)
	return effective
}

// applyV9 runs the v9 handler on a v8-shaped version map and returns the context it ran in.
func (suite *AppTestSuite) applyV9(chainID string) sdk.Context {
	suite.T().Helper()
	ctx := suite.ctx.WithChainID(chainID).WithEventManager(sdk.NewEventManager())
	versions := suite.app.ModuleManager.GetVersionMap()
	for name, version := range v8ModuleVersions {
		versions[name] = version
	}
	suite.Require().NoError(suite.app.UpgradeKeeper.SetModuleVersionMap(ctx, versions))
	plan := upgradetypes.Plan{Name: app.UpgradeV9PlanName, Height: ctx.BlockHeight()}
	suite.Require().NoError(suite.app.UpgradeKeeper.ApplyUpgrade(ctx, plan))
	suite.ctx = ctx
	return ctx
}

func (suite *AppTestSuite) typedEvent(ctx sdk.Context, msg proto.Message) proto.Message {
	suite.T().Helper()
	var found proto.Message
	for _, ev := range ctx.EventManager().ABCIEvents() {
		if ev.Type != proto.MessageName(msg) {
			continue
		}
		suite.Require().Nil(found, "event %s emitted twice", ev.Type)
		parsed, err := sdk.ParseTypedEvent(ev)
		suite.Require().NoError(err)
		found = parsed
	}
	suite.Require().NotNil(found, "event %s not emitted", proto.MessageName(msg))
	return found
}

func (suite *AppTestSuite) TestV9ReserveSweep() {
	spec := suite.chaintestSpec()
	total := spec.TotalToBurn
	tranche := spec.AmountPerBurn
	dust := math.NewInt(16)

	testCases := []struct {
		name          string
		setup         func()
		wantPrefunded math.Int
		wantSwept     math.Int
		wantReserve   math.Int // bond-denom balance left in the reserve account
		wantShortfall math.Int
		wantType      string
	}{
		{
			name: "prefunded with exactly total minus locked: escrow holds the total, reserve keeps dust",
			setup: func() {
				suite.setPeriodicReserve(tranche, 60, 21, dust)
				suite.prefundEscrow(tranche, false)
			},
			wantPrefunded: tranche, wantSwept: tranche.MulRaw(39), wantReserve: tranche.MulRaw(21).Add(dust),
			wantShortfall: math.ZeroInt(), wantType: "*types.PeriodicVestingAccount",
		},
		{
			name:          "not prefunded: spendable coins stay and the gap is the shortfall",
			setup:         func() { suite.setPeriodicReserve(tranche, 60, 21, dust) },
			wantPrefunded: math.ZeroInt(), wantSwept: tranche.MulRaw(39), wantReserve: tranche.MulRaw(21).Add(dust),
			wantShortfall: tranche, wantType: "*types.PeriodicVestingAccount",
		},
		{
			name: "under-prefunded",
			setup: func() {
				suite.setPeriodicReserve(tranche, 60, 21, dust)
				suite.prefundEscrow(tranche.QuoRaw(2), false)
			},
			wantPrefunded: tranche.QuoRaw(2), wantSwept: tranche.MulRaw(39), wantReserve: tranche.MulRaw(21).Add(dust),
			wantShortfall: tranche.QuoRaw(2), wantType: "*types.PeriodicVestingAccount",
		},
		{
			name: "over-prefunded and above the total: everything locked is still swept",
			setup: func() {
				suite.setPeriodicReserve(tranche, 60, 21, dust)
				suite.prefundEscrow(total, false)
			},
			wantPrefunded: total, wantSwept: tranche.MulRaw(39), wantReserve: tranche.MulRaw(21).Add(dust),
			wantShortfall: math.ZeroInt(), wantType: "*types.PeriodicVestingAccount",
		},
		{
			name: "upgrade after the next tranche vests: it stays in the reserve",
			setup: func() {
				suite.setPeriodicReserve(tranche, 60, 22, dust)
				suite.prefundEscrow(tranche, true)
			},
			wantPrefunded: tranche, wantSwept: tranche.MulRaw(38), wantReserve: tranche.MulRaw(22).Add(dust),
			wantShortfall: tranche, wantType: "*types.PeriodicVestingAccount",
		},
		{
			name: "fully unlocked reserve: nothing swept",
			setup: func() {
				suite.setPeriodicReserve(tranche, 60, 60, dust)
				suite.prefundEscrow(total, false)
			},
			wantPrefunded: total, wantSwept: math.ZeroInt(), wantReserve: tranche.MulRaw(60).Add(dust),
			wantShortfall: math.ZeroInt(), wantType: "*types.PeriodicVestingAccount",
		},
		{
			name: "reserve is not a periodic vesting account: config still seeded",
			setup: func() {
				suite.Require().NoError(testutil.FundAccount(suite.ctx, suite.app.BankKeeper, suite.chaintestReserve(), suite.bond(total)))
				suite.prefundEscrow(tranche, false)
			},
			wantPrefunded: tranche, wantSwept: math.ZeroInt(), wantReserve: total,
			wantShortfall: total.Sub(tranche), wantType: "*types.BaseAccount",
		},
	}

	for _, tc := range testCases {
		suite.Run(tc.name, func() {
			suite.SetupTest()
			tc.setup()
			reserve := suite.chaintestReserve()
			anchor := suite.effectiveSupply()

			ctx := suite.applyV9(chaintestID)

			cfg, found, err := suite.app.SupplyKeeper.GetBurnConfig(ctx)
			suite.Require().NoError(err)
			suite.Require().True(found)
			suite.Require().Equal(tc.wantPrefunded, cfg.Prefunded)
			suite.Require().Equal(tc.wantSwept, cfg.Swept)
			suite.Require().Equal(tc.wantShortfall, cfg.FundingShortfall())
			suite.Require().Equal(anchor, cfg.MaxSupplyAnchor, "anchor is effective supply at the upgrade block")
			suite.Require().Equal(reserve.String(), cfg.ReserveAddress)
			suite.Require().Equal(ctx.BlockTime().Unix()-spec.PeriodSeconds, cfg.ScheduleStart)
			suite.Require().Equal(tc.wantReserve, suite.app.BankKeeper.GetBalance(ctx, reserve, sdk.DefaultBondDenom).Amount)
			suite.Require().Equal(cfg.Prefunded.Add(cfg.Swept), suite.app.SupplyKeeper.Escrow(ctx, sdk.DefaultBondDenom))

			_, isBase := suite.app.AccountKeeper.GetAccount(ctx, reserve).(*authtypes.BaseAccount)
			suite.Require().True(isBase, "reserve exports as a BaseAccount")
			escrowAcc, ok := suite.app.AccountKeeper.GetAccount(ctx, authtypes.NewModuleAddress(supplytypes.ReserveBurnAccount)).(sdk.ModuleAccountI)
			suite.Require().True(ok, "reserve_burn is a module account")
			suite.Require().Equal([]string{authtypes.Burner}, escrowAcc.GetPermissions())

			escrowed, ok := suite.typedEvent(ctx, &supplytypes.EventReserveEscrowed{}).(*supplytypes.EventReserveEscrowed)
			suite.Require().True(ok)
			suite.Require().Equal(tc.wantType, escrowed.ReserveAccountType)
			suite.Require().Equal(tc.wantSwept, escrowed.Swept)
			suite.Require().Equal(tc.wantShortfall, escrowed.FundingShortfall)
			maxSet, ok := suite.typedEvent(ctx, &supplytypes.EventMaxSupplySet{}).(*supplytypes.EventMaxSupplySet)
			suite.Require().True(ok)
			suite.Require().Equal(anchor, maxSet.Anchor)

			// Burn #1 is already due and runs in the upgrade block's BeginBlocker.
			suite.Require().NoError(suite.app.SupplyKeeper.BeginBlocker(ctx))
			burned := math.MinInt(tranche, cfg.TotalEscrowed())
			summary, err := suite.app.SupplyKeeper.SupplySummary(ctx, &supplytypes.QuerySupplySummaryRequest{})
			suite.Require().NoError(err)
			suite.Require().Equal(anchor.Sub(burned), *summary.MaxSupply)
			suite.Require().True(summary.EffectiveSupply.Equal(*summary.MaxSupply), "headroom is zero right after the upgrade")
		})
	}
}

func (suite *AppTestSuite) TestV9ReserveSweepLeavesDelegatedVestingCoins() {
	spec := suite.chaintestSpec()
	tranche := spec.AmountPerBurn
	suite.setPeriodicReserve(tranche, 60, 21, math.ZeroInt())
	reserve := suite.chaintestReserve()

	vals, err := suite.app.StakingKeeper.GetBondedValidatorsByPower(suite.ctx)
	suite.Require().NoError(err)
	suite.Require().NotEmpty(vals)
	delegated := tranche.MulRaw(2)
	_, err = suite.app.StakingKeeper.Delegate(suite.ctx, reserve, delegated, stakingtypes.Unbonded, vals[0], true)
	suite.Require().NoError(err)

	ctx := suite.applyV9(chaintestID)

	cfg, found, err := suite.app.SupplyKeeper.GetBurnConfig(ctx)
	suite.Require().NoError(err)
	suite.Require().True(found)
	// LockedCoins excludes delegated vesting coins: they stay delegated and come back spendable.
	suite.Require().Equal(tranche.MulRaw(37), cfg.Swept)
	suite.Require().Equal(spec.TotalToBurn.Sub(tranche.MulRaw(37)), cfg.FundingShortfall())
	_, isBase := suite.app.AccountKeeper.GetAccount(ctx, reserve).(*authtypes.BaseAccount)
	suite.Require().True(isBase)
	valAddr, err := sdk.ValAddressFromBech32(vals[0].GetOperator())
	suite.Require().NoError(err)
	_, err = suite.app.StakingKeeper.GetDelegation(ctx, reserve, valAddr)
	suite.Require().NoError(err)
}

func (suite *AppTestSuite) TestV9UnknownChainHasNoBurnState() {
	suite.prefundEscrow(math.NewInt(1_000), false)
	ctx := suite.applyV9(testutil.ChainID)

	_, found, err := suite.app.SupplyKeeper.GetBurnConfig(ctx)
	suite.Require().NoError(err)
	suite.Require().False(found)
	summary, err := suite.app.SupplyKeeper.SupplySummary(ctx, &supplytypes.QuerySupplySummaryRequest{})
	suite.Require().NoError(err)
	suite.Require().Nil(summary.MaxSupply)
	// The escrow account still becomes a module account.
	_, ok := suite.app.AccountKeeper.GetAccount(ctx, authtypes.NewModuleAddress(supplytypes.ReserveBurnAccount)).(sdk.ModuleAccountI)
	suite.Require().True(ok)
}

func (suite *AppTestSuite) TestV9RemovesMintModuleAccount() {
	mintAddr := authtypes.NewModuleAddress("mint")
	newMintAccount := func() {
		base := suite.app.AccountKeeper.NewAccountWithAddress(suite.ctx, mintAddr)
		baseAcc, ok := base.(*authtypes.BaseAccount)
		suite.Require().True(ok)
		suite.app.AccountKeeper.SetModuleAccount(suite.ctx, authtypes.NewModuleAccount(baseAcc, "mint", authtypes.Minter))
	}

	suite.Run("empty mint account is removed and its address stays blocked", func() {
		suite.SetupTest()
		newMintAccount()
		ctx := suite.applyV9(testutil.ChainID)
		suite.Require().Nil(suite.app.AccountKeeper.GetAccount(ctx, mintAddr))
		suite.Require().True(suite.app.BlockedAddrs()[mintAddr.String()])

		sender := sdk.AccAddress("mint_sender_________")
		suite.Require().NoError(testutil.FundAccount(ctx, suite.app.BankKeeper, sender, suite.bond(math.NewInt(10))))
		_, err := bankkeeper.NewMsgServerImpl(suite.app.BankKeeper).Send(ctx, banktypes.NewMsgSend(sender, mintAddr, suite.bond(math.NewInt(10))))
		suite.Require().ErrorContains(err, "not allowed to receive funds")
	})

	suite.Run("non-empty mint account is left in place", func() {
		suite.SetupTest()
		newMintAccount()
		suite.Require().NoError(suite.app.BankKeeper.SendCoins(suite.ctx, testutil.FaucetAddress(), mintAddr, suite.bond(math.NewInt(5))))
		ctx := suite.applyV9(testutil.ChainID)
		suite.Require().NotNil(suite.app.AccountKeeper.GetAccount(ctx, mintAddr))
	})
}

func (suite *AppTestSuite) TestBondDenomMintRestriction() {
	for _, module := range []string{"transfer", supplytypes.ReserveBurnAccount, stakingtypes.BondedPoolName} {
		err := suite.app.BankKeeper.MintCoins(suite.ctx, module, suite.bond(math.OneInt()))
		suite.Require().ErrorContains(err, "minting "+sdk.DefaultBondDenom+" is disabled", module)
	}
	// IBC vouchers are still minted by the transfer module.
	suite.Require().NoError(suite.app.BankKeeper.MintCoins(suite.ctx, "transfer", sdk.NewCoins(sdk.NewInt64Coin("ibc/ABCD", 7))))
}

func (suite *AppTestSuite) TestReserveBurnSpecs() {
	specs := app.ReserveBurnSpecs()
	suite.Require().Len(specs, 3)
	for chainID, spec := range specs {
		_, bz, err := bech32.DecodeAndConvert(spec.ReserveAddress)
		suite.Require().NoError(err, chainID)
		suite.Require().Len(bz, 20, chainID)
		slots := int64(spec.LastSeq - spec.FirstSeq + 1)
		suite.Require().Equal(spec.TotalToBurn, spec.AmountPerBurn.MulRaw(slots), chainID)
		suite.Require().Positive(spec.PeriodSeconds, chainID)
	}

	mainnet := specs["crypto-org-chain-mainnet-1"]
	suite.Require().Equal("cro198pra975lcj526974r80fflr6retphnl3l7f4h", mainnet.ReserveAddress)
	suite.Require().Equal(math.NewIntWithDecimal(5, 18), mainnet.TotalToBurn, "50B CRO")
	suite.Require().Equal(uint32(21), mainnet.FirstSeq)
	suite.Require().Equal(uint32(60), mainnet.LastSeq)
	suite.Require().Equal(int64(1742267037), mainnet.ScheduleStart)
	suite.Require().Equal(int64(2628000), mainnet.PeriodSeconds)
	suite.Require().Equal("tcro1t7y7hzl3spx8pdqfzsmw5u5n3y2fwg2nh9rngm", specs["testnet-croeseid-4"].ReserveAddress)
	suite.Require().Zero(specs["testnet-croeseid-4"].ScheduleStart, "testnets burn #1 in the upgrade block")
}

func (suite *AppTestSuite) TestV9CroeseidSweepsSpendableReserve() {
	const croeseidID = "testnet-croeseid-4"
	spec := app.ReserveBurnSpecs()[croeseidID]
	total := spec.TotalToBurn
	minted := math.NewIntWithDecimal(7, 18)
	zero := math.ZeroInt()
	_, bz, err := bech32.DecodeAndConvert(spec.ReserveAddress)
	suite.Require().NoError(err)
	reserve := sdk.AccAddress(bz)
	escrow := authtypes.NewModuleAddress(supplytypes.ReserveBurnAccount)
	funder := sdk.AccAddress("croeseid_funder_____")

	const (
		vested = iota + 1
		plain
		missing
	)
	testCases := []struct {
		name           string
		account        int
		reserveBalance math.Int
		prefund        math.Int
		failSend       bool
		wantMoved      math.Int
		wantShortfall  math.Int
	}{
		{name: "live state: 70B vested, not prefunded", account: vested, reserveBalance: minted, prefund: zero, wantMoved: total, wantShortfall: zero},
		{name: "partly prefunded", account: vested, reserveBalance: minted, prefund: math.NewInt(7), wantMoved: total.SubRaw(7), wantShortfall: zero},
		{name: "exactly prefunded", account: vested, reserveBalance: minted, prefund: total, wantMoved: zero, wantShortfall: zero},
		{name: "over-prefunded", account: vested, reserveBalance: minted, prefund: total.AddRaw(7), wantMoved: zero, wantShortfall: zero},
		{name: "reserve holds exactly the total", account: vested, reserveBalance: total, prefund: zero, wantMoved: total, wantShortfall: zero},
		{name: "reserve below the total", account: vested, reserveBalance: total.SubRaw(9), prefund: zero, wantMoved: total.SubRaw(9), wantShortfall: math.NewInt(9)},
		{name: "reserve holds less than one burn", account: vested, reserveBalance: math.NewInt(1), prefund: zero, wantMoved: math.NewInt(1), wantShortfall: total.SubRaw(1)},
		{name: "empty reserve", account: vested, reserveBalance: zero, prefund: zero, wantMoved: zero, wantShortfall: total},
		{name: "empty reserve, partly prefunded", account: vested, reserveBalance: zero, prefund: math.NewInt(7), wantMoved: zero, wantShortfall: total.SubRaw(7)},
		{name: "reserve account does not exist", account: missing, reserveBalance: zero, prefund: zero, wantMoved: zero, wantShortfall: total},
		{name: "reserve is a plain account", account: plain, reserveBalance: minted, prefund: zero, wantMoved: total, wantShortfall: zero},
		{name: "send fails: nothing moves", account: vested, reserveBalance: minted, prefund: zero, failSend: true, wantMoved: zero, wantShortfall: total},
	}
	for _, tc := range testCases {
		suite.Run(tc.name, func() {
			suite.app = testutil.Setup(false, func(a *app.ChainApp, gs app.GenesisState) app.GenesisState {
				var bankGenesis banktypes.GenesisState
				a.AppCodec().MustUnmarshalJSON(gs[banktypes.ModuleName], &bankGenesis)
				coins := suite.bond(minted.MulRaw(2))
				bankGenesis.Balances = append(bankGenesis.Balances, banktypes.Balance{Address: funder.String(), Coins: coins})
				bankGenesis.Supply = bankGenesis.Supply.Add(coins...)
				gs[banktypes.ModuleName] = a.AppCodec().MustMarshalJSON(&bankGenesis)
				return gs
			})
			suite.ctx = suite.app.NewContext(false).WithBlockHeader(tmproto.Header{
				Height: 1, ChainID: testutil.ChainID, Time: time.Date(2026, 12, 21, 5, 0, 0, 0, time.UTC),
			})
			bank := suite.app.BankKeeper
			if tc.reserveBalance.IsPositive() {
				suite.Require().NoError(bank.SendCoins(suite.ctx, funder, reserve, suite.bond(tc.reserveBalance)))
			}
			if tc.prefund.IsPositive() {
				suite.Require().NoError(bank.SendCoins(suite.ctx, funder, escrow, suite.bond(tc.prefund)))
			}
			switch tc.account {
			case vested:
				// v5 stored the reserve with account number 0, which another account already had.
				base := authtypes.NewBaseAccount(reserve, nil, 0, 0)
				periods := vestingtypes.Periods{{Length: 36000, Amount: suite.bond(minted)}}
				pva, err := vestingtypes.NewPeriodicVestingAccount(base, suite.bond(minted), 1741152255, periods)
				suite.Require().NoError(err)
				bz, err := suite.app.AppCodec().MarshalInterface(pva)
				suite.Require().NoError(err)
				key := append(authtypes.AddressStoreKeyPrefix.Bytes(), reserve...)
				suite.ctx.KVStore(suite.app.GetKey(authtypes.StoreKey)).Set(key, bz)
			case missing:
				suite.Require().Nil(suite.app.AccountKeeper.GetAccount(suite.ctx, reserve))
			}
			if tc.failSend {
				bank.AppendSendRestriction(func(_ context.Context, from, to sdk.AccAddress, _ sdk.Coins) (sdk.AccAddress, error) {
					if from.Equals(reserve) {
						return nil, errors.New("send rejected")
					}
					return to, nil
				})
			}
			numberZero, err := suite.app.AccountKeeper.Accounts.Indexes.Number.MatchExact(suite.ctx, 0)
			suite.Require().NoError(err)
			suite.Require().NotEqual(reserve, numberZero)
			anchor := suite.effectiveSupply()
			escrowed := tc.prefund.Add(tc.wantMoved)

			ctx := suite.applyV9(croeseidID)

			k := suite.app.SupplyKeeper
			cfg, found, err := k.GetBurnConfig(ctx)
			suite.Require().NoError(err)
			suite.Require().True(found)
			suite.Require().Equal(tc.prefund.String(), cfg.Prefunded.String())
			suite.Require().Equal(tc.wantMoved.String(), cfg.Swept.String())
			suite.Require().Equal(tc.wantShortfall.String(), cfg.FundingShortfall().String())
			suite.Require().Equal(anchor, cfg.MaxSupplyAnchor, "moving coins to the escrow does not change supply")
			suite.Require().Equal(escrowed.String(), k.Escrow(ctx, sdk.DefaultBondDenom).String())
			suite.Require().Equal(tc.reserveBalance.Sub(tc.wantMoved).String(), bank.GetBalance(ctx, reserve, sdk.DefaultBondDenom).Amount.String())

			for _, addr := range []sdk.AccAddress{numberZero, reserve} {
				if acc := suite.app.AccountKeeper.GetAccount(ctx, addr); acc != nil {
					suite.Require().NotPanics(func() { suite.app.AccountKeeper.SetAccount(ctx, acc) }, "account sharing number 0 stays usable")
				}
			}

			burned := zero
			for seq := spec.FirstSeq; seq <= spec.LastSeq; seq++ {
				ctx = ctx.WithBlockTime(time.Unix(cfg.DueTime(seq), 0))
				suite.Require().NoError(k.BeginBlocker(ctx))
				record, err := k.BurnRecords.Get(ctx, seq)
				suite.Require().NoError(err)
				want := math.MinInt(spec.AmountPerBurn, escrowed.Sub(burned))
				suite.Require().Equal(want.String(), record.BurnedAmount.String(), "burn #%d", seq)
				burned = burned.Add(want)
			}
			suite.Require().Equal(math.MinInt(total, escrowed).String(), burned.String())
			suite.Require().Equal(escrowed.Sub(burned).String(), k.Escrow(ctx, sdk.DefaultBondDenom).String())
			suite.Require().Equal(anchor.Sub(burned).String(), suite.effectiveSupply().String())
		})
	}
}

func (suite *AppTestSuite) TestMintAndInflationAreGone() {
	for _, typeURL := range []string{
		"/chainmain.inflation.v1.MsgUpdateParams",
		"/cosmos.mint.v1beta1.MsgUpdateParams",
	} {
		_, err := suite.app.InterfaceRegistry().Resolve(typeURL)
		suite.Require().Error(err, "%s must not decode, so no proposal can carry it", typeURL)
	}
	for _, route := range []string{
		"/chainmain.inflation.v1.Query/Params",
		"/cosmos.mint.v1beta1.Query/Params",
		"/cosmos.mint.v1beta1.Query/Inflation",
		"/cosmos.mint.v1beta1.Query/AnnualProvisions",
		"/chainmain.supply.v1.Query/LiquidSupply",
	} {
		suite.Require().Nil(suite.app.GRPCQueryRouter().Route(route), route)
	}
	suite.Require().NotNil(suite.app.GRPCQueryRouter().Route("/chainmain.supply.v1.Query/SupplySummary"))
}

func (suite *AppTestSuite) TestV9MainnetReserveBurnSchedule() {
	const mainnetID = "crypto-org-chain-mainnet-1"
	mustInt := func(s string) math.Int {
		v, ok := math.NewIntFromString(s)
		suite.Require().True(ok, s)
		return v
	}
	total := math.NewIntWithDecimal(5, 18)
	perBurn := math.NewIntWithDecimal(125, 15)
	tranche := mustInt("116666666666666666")
	locked := mustInt("4550000000000000014")
	prefund := mustInt("449999999999999986")
	funder := sdk.AccAddress("mainnet_funder______")

	suite.app = testutil.Setup(false, func(a *app.ChainApp, gs app.GenesisState) app.GenesisState {
		var bankGenesis banktypes.GenesisState
		a.AppCodec().MustUnmarshalJSON(gs[banktypes.ModuleName], &bankGenesis)
		coins := suite.bond(total)
		bankGenesis.Balances = append(bankGenesis.Balances, banktypes.Balance{Address: funder.String(), Coins: coins})
		bankGenesis.Supply = bankGenesis.Supply.Add(coins...)
		gs[banktypes.ModuleName] = a.AppCodec().MustMarshalJSON(&bankGenesis)
		return gs
	})
	upgradeTime := time.Date(2027, 1, 12, 6, 47, 9, 0, time.UTC)
	suite.ctx = suite.app.NewContext(false).WithBlockHeader(tmproto.Header{Height: 1, ChainID: testutil.ChainID, Time: upgradeTime})

	spec := app.ReserveBurnSpecs()[mainnetID]
	_, bz, err := bech32.DecodeAndConvert(spec.ReserveAddress)
	suite.Require().NoError(err)
	reserve := sdk.AccAddress(bz)
	escrow := authtypes.NewModuleAddress(supplytypes.ReserveBurnAccount)
	bank := suite.app.BankKeeper

	suite.Require().NoError(bank.SendCoins(suite.ctx, funder, reserve, suite.bond(locked)))
	suite.Require().NoError(bank.SendCoins(suite.ctx, funder, escrow, suite.bond(prefund)))
	periods := make(vestingtypes.Periods, 60)
	for i := range periods {
		periods[i] = vestingtypes.Period{Length: spec.PeriodSeconds, Amount: suite.bond(tranche)}
	}
	periods[59].Amount = suite.bond(tranche.AddRaw(40))
	base, ok := suite.app.AccountKeeper.GetAccount(suite.ctx, reserve).(*authtypes.BaseAccount)
	suite.Require().True(ok)
	pva, err := vestingtypes.NewPeriodicVestingAccount(base, suite.bond(math.NewIntWithDecimal(7, 18)), spec.ScheduleStart, periods)
	suite.Require().NoError(err)
	suite.app.AccountKeeper.SetAccount(suite.ctx, pva)

	ctx := suite.applyV9(mainnetID)
	k := suite.app.SupplyKeeper
	cfg, found, err := k.GetBurnConfig(ctx)
	suite.Require().NoError(err)
	suite.Require().True(found)
	suite.Require().Equal(locked, cfg.Swept)
	suite.Require().Equal(prefund, cfg.Prefunded)
	suite.Require().True(cfg.FundingShortfall().IsZero())
	suite.Require().Equal(total, k.Escrow(ctx, sdk.DefaultBondDenom))
	suite.Require().True(bank.GetBalance(ctx, reserve, sdk.DefaultBondDenom).IsZero())

	nextSeq := func() uint32 {
		seq, err := k.NextBurnSeq.Get(ctx)
		suite.Require().NoError(err)
		return seq
	}
	suite.Require().NoError(k.BeginBlocker(ctx))
	suite.Require().Equal(uint32(22), nextSeq(), "only the catch-up burn #21 runs in the upgrade block")

	suite.Require().Equal(time.Date(2027, 1, 16, 7, 3, 57, 0, time.UTC), time.Unix(cfg.DueTime(22), 0).UTC())
	suite.Require().Equal(time.Date(2030, 3, 17, 3, 3, 57, 0, time.UTC), time.Unix(cfg.DueTime(60), 0).UTC())
	for seq := uint32(22); seq <= spec.LastSeq; seq++ {
		ctx = ctx.WithBlockTime(time.Unix(cfg.DueTime(seq)-1, 0))
		suite.Require().NoError(k.BeginBlocker(ctx))
		suite.Require().Equal(seq, nextSeq(), "burn #%d must not run before its due time", seq)
		ctx = ctx.WithBlockTime(time.Unix(cfg.DueTime(seq), 0))
		suite.Require().NoError(k.BeginBlocker(ctx))
		suite.Require().Equal(seq+1, nextSeq())
	}

	burned, err := k.GetTotalBurned(ctx)
	suite.Require().NoError(err)
	suite.Require().Equal(total, burned)
	suite.Require().True(k.Escrow(ctx, sdk.DefaultBondDenom).IsZero())
	suite.Require().Equal(cfg.MaxSupplyAnchor.Sub(total), cfg.MaxSupply(burned))
	effective, _, _ := k.EffectiveSupply(ctx, sdk.DefaultBondDenom)
	suite.Require().Equal(cfg.MaxSupply(burned), effective)
	err = k.BurnRecords.Walk(ctx, nil, func(seq uint32, r supplytypes.BurnRecord) (bool, error) {
		suite.Require().Equal(perBurn, r.BurnedAmount, "burn #%d", seq)
		return false, nil
	})
	suite.Require().NoError(err)
}
