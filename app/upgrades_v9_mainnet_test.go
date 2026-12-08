package app_test

import (
	"time"

	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/crypto-org-chain/chain-main/v8/app"
	"github.com/crypto-org-chain/chain-main/v8/testutil"
	supplytypes "github.com/crypto-org-chain/chain-main/v8/x/supply/types"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/bech32"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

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
