package keeper_test

import (
	"context"
	"testing"
	"time"

	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/cosmos/gogoproto/proto"
	"github.com/crypto-org-chain/chain-main/v8/app"
	"github.com/crypto-org-chain/chain-main/v8/testutil"
	"github.com/crypto-org-chain/chain-main/v8/x/supply/keeper"
	"github.com/crypto-org-chain/chain-main/v8/x/supply/types"
	"github.com/stretchr/testify/suite"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

const (
	testPeriod   = int64(3600)
	testFirstSeq = uint32(21)
	testLastSeq  = uint32(60)
	testSlots    = int64(testLastSeq - testFirstSeq + 1)
)

var testStart = time.Date(2025, 3, 18, 3, 3, 57, 0, time.UTC)

type KeeperSuite struct {
	suite.Suite

	app         *app.ChainApp
	ctx         sdk.Context
	keeper      keeper.Keeper
	queryClient types.QueryClient
	bondDenom   string
}

func TestKeeperSuite(t *testing.T) {
	suite.Run(t, new(KeeperSuite))
}

func (s *KeeperSuite) SetupTest() {
	s.app = testutil.Setup(false, nil)
	s.ctx = s.app.BaseApp.NewContext(false).WithBlockHeader(tmproto.Header{ChainID: testutil.ChainID, Height: 2, Time: testStart})
	s.keeper = s.app.SupplyKeeper
	bondDenom, err := s.app.StakingKeeper.BondDenom(s.ctx)
	s.Require().NoError(err)
	s.bondDenom = bondDenom
	s.resetQueryClient()
}

func (s *KeeperSuite) resetQueryClient() {
	queryHelper := baseapp.NewQueryServerTestHelper(s.ctx, s.app.InterfaceRegistry())
	types.RegisterQueryServer(queryHelper, s.keeper)
	s.queryClient = types.NewQueryClient(queryHelper)
}

func (s *KeeperSuite) bond(amt math.Int) sdk.Coins {
	return sdk.NewCoins(sdk.NewCoin(s.bondDenom, amt))
}

func (s *KeeperSuite) escrow() math.Int {
	return s.keeper.Escrow(s.ctx, s.bondDenom)
}

// seedConfig prefunds the escrow, simulates a sweep and writes a config the way the upgrade
// handler does. Slot k is due at testStart + (k - testFirstSeq) hours.
func (s *KeeperSuite) seedConfig(perBurn, prefunded, swept math.Int) types.BurnConfig {
	s.T().Helper()
	if escrowed := prefunded.Add(swept); escrowed.IsPositive() {
		s.Require().NoError(testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, types.ReserveBurnAccount, s.bond(escrowed)))
	}
	effective, _, _ := s.keeper.EffectiveSupply(s.ctx, s.bondDenom)
	cfg := types.BurnConfig{
		TotalToBurn:     perBurn.MulRaw(testSlots),
		AmountPerBurn:   perBurn,
		FirstSeq:        testFirstSeq,
		LastSeq:         testLastSeq,
		ScheduleStart:   testStart.Unix() - int64(testFirstSeq)*testPeriod,
		PeriodSeconds:   testPeriod,
		ReserveAddress:  sdk.AccAddress("reserve_address_____").String(),
		MaxSupplyAnchor: effective,
		Prefunded:       prefunded,
		Swept:           swept,
	}
	s.Require().NoError(s.keeper.SetBurnState(s.ctx, cfg))
	return cfg
}

func (s *KeeperSuite) at(seq uint32) sdk.Context {
	return s.ctx.WithBlockTime(testStart.Add(time.Duration(int64(seq-testFirstSeq)*testPeriod) * time.Second))
}

func (s *KeeperSuite) beginBlock(ctx sdk.Context) sdk.Context {
	s.T().Helper()
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	s.Require().NoError(s.keeper.BeginBlocker(ctx))
	s.ctx = ctx
	return ctx
}

func (s *KeeperSuite) totalBurned() math.Int {
	total, err := s.keeper.GetTotalBurned(s.ctx)
	s.Require().NoError(err)
	return total
}

func (s *KeeperSuite) nextSeq() uint32 {
	seq, err := s.keeper.NextBurnSeq.Get(s.ctx)
	s.Require().NoError(err)
	return seq
}

// assertInvariants checks the ADR 008 equalities that must hold after every block.
func (s *KeeperSuite) assertInvariants(cfg types.BurnConfig) {
	s.T().Helper()
	total := s.totalBurned()
	s.Require().Equal(cfg.Prefunded.Add(cfg.Swept), s.escrow().Add(total), "escrow + total_burned == prefunded + swept")

	resp, err := s.queryClient.SupplySummary(s.ctx, &types.QuerySupplySummaryRequest{})
	s.Require().NoError(err)
	s.Require().Equal(cfg.MaxSupplyAnchor.Sub(total), *resp.MaxSupply, "max_supply == anchor - total_burned")
	s.Require().True(resp.EffectiveSupply.LTE(*resp.MaxSupply), "effective_supply <= max_supply")
}

func (s *KeeperSuite) events(ctx sdk.Context, msg proto.Message) []proto.Message {
	s.T().Helper()
	var out []proto.Message
	for _, ev := range ctx.EventManager().ABCIEvents() {
		if ev.Type != proto.MessageName(msg) {
			continue
		}
		parsed, err := sdk.ParseTypedEvent(ev)
		s.Require().NoError(err)
		out = append(out, parsed)
	}
	return out
}

func (s *KeeperSuite) TestNoConfigIsNoOp() {
	_, bankSupply, _ := s.keeper.EffectiveSupply(s.ctx, s.bondDenom)
	ctx := s.beginBlock(s.ctx.WithBlockTime(testStart.Add(1000 * time.Hour)))
	s.Require().Empty(ctx.EventManager().Events())
	_, after, _ := s.keeper.EffectiveSupply(s.ctx, s.bondDenom)
	s.Require().Equal(bankSupply, after)

	// Without a configuration there is no cap: effective supply can rise freely.
	s.fundBurnAddress(math.NewInt(1_000_000))
	s.moveOutOfBurnAddress(math.NewInt(1_000_000))
	s.Require().NotPanics(func() { s.beginBlock(s.ctx) })

	resp, err := s.queryClient.SupplySummary(s.ctx, &types.QuerySupplySummaryRequest{})
	s.Require().NoError(err)
	s.Require().Nil(resp.MaxSupply)
	s.Require().Nil(resp.MaxSupplyAnchor)
	s.Require().Nil(resp.Headroom)
	s.Require().True(resp.TotalReserveBurned.IsZero())

	_, err = s.queryClient.ReserveBurnStatus(s.ctx, &types.QueryReserveBurnStatusRequest{})
	s.Require().Equal(codes.NotFound, grpcstatus.Code(err), err)
}

func (s *KeeperSuite) TestFullScheduleBurnsExactly() {
	perBurn := math.NewInt(1_250_000_000)
	cfg := s.seedConfig(perBurn, perBurn.MulRaw(4), perBurn.MulRaw(testSlots-4))
	_, supplyBefore, _ := s.keeper.EffectiveSupply(s.ctx, s.bondDenom)

	// Just before the first due time nothing happens.
	s.beginBlock(s.at(testFirstSeq).WithBlockTime(testStart.Add(-time.Second)))
	s.Require().Equal(testFirstSeq, s.nextSeq())

	for seq := testFirstSeq; seq <= testLastSeq; seq++ {
		ctx := s.beginBlock(s.at(seq))
		s.Require().Equal(seq+1, s.nextSeq())
		burns := s.events(ctx, &types.EventReserveBurn{})
		s.Require().Len(burns, 1)
		ev, ok := burns[0].(*types.EventReserveBurn)
		s.Require().True(ok)
		s.Require().Equal(seq, ev.Seq)
		s.Require().Equal(cfg.DueTime(seq), ev.ScheduledTime)
		s.Require().Equal(perBurn, ev.Burned)
		s.Require().Empty(s.events(ctx, &types.EventReserveBurnShortfall{}))
		s.assertInvariants(cfg)
	}

	s.Require().Equal(cfg.TotalToBurn, s.totalBurned())
	s.Require().True(s.escrow().IsZero())
	_, supplyAfter, _ := s.keeper.EffectiveSupply(s.ctx, s.bondDenom)
	s.Require().Equal(supplyBefore.Sub(cfg.TotalToBurn), supplyAfter)

	// One record per slot, keyed by seq.
	for seq := testFirstSeq; seq <= testLastSeq; seq++ {
		r, err := s.keeper.BurnRecords.Get(s.ctx, seq)
		s.Require().NoError(err)
		s.Require().Equal(seq, r.Seq)
		s.Require().Equal(cfg.DueTime(seq), r.ScheduledTime)
		s.Require().Equal(perBurn, r.BurnedAmount)
	}

	// The schedule is over: later blocks change nothing.
	ctx := s.beginBlock(s.at(testLastSeq + 5))
	s.Require().Empty(s.events(ctx, &types.EventReserveBurn{}))
	s.Require().Equal(testLastSeq+1, s.nextSeq())
}

func (s *KeeperSuite) TestOverdueBurnsRunInOneBlock() {
	perBurn := math.NewInt(1_000)
	cfg := s.seedConfig(perBurn, perBurn.MulRaw(testSlots), math.ZeroInt())

	ctx := s.beginBlock(s.at(testFirstSeq + 4))
	s.Require().Len(s.events(ctx, &types.EventReserveBurn{}), 5)
	s.Require().Equal(testFirstSeq+5, s.nextSeq())
	s.Require().Equal(perBurn.MulRaw(5), s.totalBurned())
	s.assertInvariants(cfg)
}

func (s *KeeperSuite) TestShortEscrowBurnsWhatIsLeft() {
	perBurn := math.NewInt(1_000)
	// Two and a half burns available; the escrow cannot be topped up later.
	cfg := s.seedConfig(perBurn, math.NewInt(2_500), math.ZeroInt())
	s.Require().Equal(math.NewInt(37_500), cfg.FundingShortfall())

	s.beginBlock(s.at(testFirstSeq + 1))
	s.assertInvariants(cfg)

	ctx := s.beginBlock(s.at(testFirstSeq + 2))
	shortfalls := s.events(ctx, &types.EventReserveBurnShortfall{})
	s.Require().Len(shortfalls, 1)
	s.Require().Equal(&types.EventReserveBurnShortfall{Seq: testFirstSeq + 2, Due: perBurn, Burned: math.NewInt(500)}, shortfalls[0])
	s.assertInvariants(cfg)

	// Zero escrow: nothing burned, a shortfall with zero, the slot still advances (no carry-over).
	ctx = s.beginBlock(s.at(testFirstSeq + 3))
	shortfalls = s.events(ctx, &types.EventReserveBurnShortfall{})
	s.Require().Len(shortfalls, 1)
	s.Require().Equal(&types.EventReserveBurnShortfall{Seq: testFirstSeq + 3, Due: perBurn, Burned: math.ZeroInt()}, shortfalls[0])
	s.Require().Equal(testFirstSeq+4, s.nextSeq())
	s.Require().Equal(math.NewInt(2_500), s.totalBurned())
	s.assertInvariants(cfg)

	rec, err := s.keeper.BurnRecords.Get(s.ctx, testFirstSeq+3)
	s.Require().NoError(err)
	s.Require().True(rec.BurnedAmount.IsZero())
	s.Require().Equal(perBurn, rec.DueAmount)
}

func (s *KeeperSuite) TestOverPrefundedEscrowKeepsExcess() {
	perBurn := math.NewInt(1_000)
	excess := math.NewInt(777)
	cfg := s.seedConfig(perBurn, perBurn.MulRaw(testSlots).Add(excess), math.NewInt(10))
	status, err := s.queryClient.ReserveBurnStatus(s.ctx, &types.QueryReserveBurnStatusRequest{})
	s.Require().NoError(err)
	s.Require().Equal(math.ZeroInt(), status.FundingShortfall, "more escrowed than due never gives a negative shortfall")

	s.beginBlock(s.at(testLastSeq))
	s.Require().Equal(cfg.TotalToBurn, s.totalBurned())
	s.Require().Equal(excess.AddRaw(10), s.escrow())
	s.assertInvariants(cfg)
}

type failingBank struct {
	types.BankKeeper
	fail bool
}

func (b *failingBank) BurnCoins(ctx context.Context, moduleName string, amt sdk.Coins) error {
	if b.fail {
		panic("forced burn failure")
	}
	return b.BankKeeper.BurnCoins(ctx, moduleName, amt)
}

func (s *KeeperSuite) TestFailedBurnIsRetried() {
	perBurn := math.NewInt(1_000)
	cfg := s.seedConfig(perBurn, perBurn.MulRaw(testSlots), math.ZeroInt())

	bank := &failingBank{BankKeeper: s.app.BankKeeper, fail: true}
	k := keeper.NewKeeper(s.app.AppCodec(), runtime.NewKVStoreService(s.app.GetKey(types.StoreKey)), bank, s.app.AccountKeeper, s.app.StakingKeeper)
	_, supplyBefore, _ := s.keeper.EffectiveSupply(s.ctx, s.bondDenom)

	ctx := s.at(testFirstSeq).WithEventManager(sdk.NewEventManager())
	s.Require().NoError(k.BeginBlocker(ctx))
	failed := s.events(ctx, &types.EventReserveBurnFailed{})
	s.Require().Len(failed, 1)
	ev, ok := failed[0].(*types.EventReserveBurnFailed)
	s.Require().True(ok)
	s.Require().Equal(testFirstSeq, ev.Seq)
	s.Require().Contains(ev.Error, "forced burn failure")
	s.Require().Empty(s.events(ctx, &types.EventReserveBurn{}))

	s.ctx = ctx
	s.Require().Equal(testFirstSeq, s.nextSeq())
	s.Require().True(s.totalBurned().IsZero())
	_, supplyAfter, _ := s.keeper.EffectiveSupply(s.ctx, s.bondDenom)
	s.Require().Equal(supplyBefore, supplyAfter)
	has, err := s.keeper.BurnRecords.Has(s.ctx, testFirstSeq)
	s.Require().NoError(err)
	s.Require().False(has)

	bank.fail = false
	ctx = s.at(testFirstSeq).WithEventManager(sdk.NewEventManager())
	s.Require().NoError(k.BeginBlocker(ctx))
	s.ctx = ctx
	s.Require().Len(s.events(ctx, &types.EventReserveBurn{}), 1)
	s.Require().Equal(testFirstSeq+1, s.nextSeq())
	s.assertInvariants(cfg)
}

func (s *KeeperSuite) fundBurnAddress(amt math.Int) {
	s.T().Helper()
	s.Require().NoError(testutil.FundAccount(s.ctx, s.app.BankKeeper, types.BurnAddress(), s.bond(amt)))
}

// moveOutOfBurnAddress does what nobody can do without the all-zero key: it is the only
// way left to raise effective supply once minting the bond denom is disabled.
func (s *KeeperSuite) moveOutOfBurnAddress(amt math.Int) {
	s.T().Helper()
	s.Require().NoError(s.app.BankKeeper.SendCoins(s.ctx, types.BurnAddress(), sdk.AccAddress("burn_address_thief__"), s.bond(amt)))
}

func (s *KeeperSuite) TestMintingBondDenomIsRejected() {
	err := s.app.BankKeeper.MintCoins(s.ctx, "transfer", s.bond(math.OneInt()))
	s.Require().ErrorContains(err, "minting "+s.bondDenom+" is disabled")
	s.Require().NoError(s.app.BankKeeper.MintCoins(s.ctx, "transfer", sdk.NewCoins(sdk.NewInt64Coin("ibc/voucher", 1))))
}

func (s *KeeperSuite) TestCapCheckHalts() {
	perBurn := math.NewInt(1_000)
	s.fundBurnAddress(perBurn)
	cfg := s.seedConfig(perBurn, perBurn.MulRaw(testSlots), math.ZeroInt())
	s.Require().NotPanics(func() { s.beginBlock(s.at(testFirstSeq)) })

	s.moveOutOfBurnAddress(perBurn)
	effective, _, _ := s.keeper.EffectiveSupply(s.ctx, s.bondDenom)
	maxSupply := cfg.MaxSupply(s.totalBurned())
	s.Require().Equal(maxSupply.Add(perBurn), effective)
	s.Require().PanicsWithValue(
		"effective supply exceeds maximum supply: "+effective.String()+" > "+maxSupply.String(),
		func() { _ = s.keeper.BeginBlocker(s.ctx) },
	)
}

func (s *KeeperSuite) TestCapAtExactAnchorPasses() {
	s.seedConfig(math.NewInt(1_000), math.ZeroInt(), math.ZeroInt())
	s.Require().NotPanics(func() { s.beginBlock(s.ctx) })
	resp, err := s.queryClient.SupplySummary(s.ctx, &types.QuerySupplySummaryRequest{})
	s.Require().NoError(err)
	s.Require().True(resp.Headroom.IsZero())
}

func (s *KeeperSuite) TestOtherSupplyReductionsGrowHeadroom() {
	perBurn := math.NewInt(1_000)
	cfg := s.seedConfig(perBurn, perBurn.MulRaw(testSlots), math.ZeroInt())
	summary := func() *types.QuerySupplySummaryResponse {
		resp, err := s.queryClient.SupplySummary(s.ctx, &types.QuerySupplySummaryRequest{})
		s.Require().NoError(err)
		return resp
	}
	before := summary()

	// Transfer to the burn address: effective supply falls, bank supply and max unchanged.
	s.Require().NoError(s.app.BankKeeper.SendCoins(s.ctx, testutil.FaucetAddress(), types.BurnAddress(), s.bond(math.NewInt(300))))
	afterTransfer := summary()
	s.Require().Equal(before.TotalSupply, afterTransfer.TotalSupply)
	s.Require().Equal(*before.MaxSupply, *afterTransfer.MaxSupply)
	s.Require().Equal(before.EffectiveSupply.SubRaw(300), afterTransfer.EffectiveSupply)
	s.Require().Equal(before.Headroom.AddRaw(300), *afterTransfer.Headroom)
	s.Require().Equal(before.BurnAddressBalance.AddRaw(300), afterTransfer.BurnAddressBalance)

	// Another burn (e.g. a gov deposit): bank and effective supply fall, max unchanged.
	s.Require().NoError(testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, "gov", s.bond(math.NewInt(200))))
	s.Require().NoError(s.app.BankKeeper.BurnCoins(s.ctx, "gov", s.bond(math.NewInt(200))))
	afterBurn := summary()
	s.Require().Equal(afterTransfer.TotalSupply.SubRaw(200), afterBurn.TotalSupply)
	s.Require().Equal(*before.MaxSupply, *afterBurn.MaxSupply)
	s.Require().Equal(afterTransfer.Headroom.AddRaw(200), *afterBurn.Headroom)

	s.Require().NotPanics(func() { s.beginBlock(s.at(testFirstSeq)) })
	s.assertInvariants(cfg)
}

func (s *KeeperSuite) TestSendToReserveBurnIsRejected() {
	s.seedConfig(math.NewInt(1_000), math.NewInt(1_000), math.ZeroInt())
	escrowAddr := authtypes.NewModuleAddress(types.ReserveBurnAccount)
	s.Require().True(s.app.BlockedAddrs()[escrowAddr.String()])

	sender := sdk.AccAddress("reserve_sender______")
	s.Require().NoError(testutil.FundAccount(s.ctx, s.app.BankKeeper, sender, s.bond(math.NewInt(10))))
	msg := banktypes.NewMsgSend(sender, escrowAddr, s.bond(math.NewInt(10)))
	_, err := bankkeeper.NewMsgServerImpl(s.app.BankKeeper).Send(s.ctx, msg)
	s.Require().ErrorContains(err, "not allowed to receive funds")
	s.Require().Equal(math.NewInt(1_000), s.escrow())
}

func (s *KeeperSuite) TestQueries() {
	perBurn := math.NewInt(1_000)
	cfg := s.seedConfig(perBurn, perBurn.MulRaw(10), math.NewInt(5))
	s.beginBlock(s.at(testFirstSeq + 2))
	// Two more slots are due but not executed in this view: query at a later time.
	s.ctx = s.at(testFirstSeq + 4)
	s.resetQueryClient()

	status, err := s.queryClient.ReserveBurnStatus(s.ctx, &types.QueryReserveBurnStatusRequest{})
	s.Require().NoError(err)
	s.Require().Equal(cfg, *status.Config)
	s.Require().Equal(perBurn.MulRaw(10).AddRaw(5), status.TotalEscrowed)
	s.Require().Equal(perBurn.MulRaw(3), status.TotalBurned)
	s.Require().Equal(perBurn.MulRaw(7).AddRaw(5), status.Escrow)
	s.Require().Equal(cfg.TotalToBurn.Sub(perBurn.MulRaw(3)), status.Remaining)
	// 40 × 1,000 due, 10,005 escrowed
	s.Require().Equal(math.NewInt(29_995), status.FundingShortfall)
	s.Require().Equal(testFirstSeq+3, status.NextSeq)
	s.Require().Equal(cfg.DueTime(testFirstSeq+3), status.NextDueTime)
	s.Require().Equal(perBurn, status.NextDueAmount)
	s.Require().Len(status.Schedule, int(testSlots))
	for _, slot := range status.Schedule {
		want := types.BurnSlotStatus_BURN_SLOT_STATUS_FUTURE
		switch {
		case slot.Seq < testFirstSeq+3:
			want = types.BurnSlotStatus_BURN_SLOT_STATUS_DONE
		case slot.Seq <= testFirstSeq+4:
			want = types.BurnSlotStatus_BURN_SLOT_STATUS_DUE
		}
		s.Require().Equal(want, slot.Status, "slot %d", slot.Seq)
		s.Require().Equal(cfg.DueTime(slot.Seq), slot.DueTime)
	}

	page1, err := s.queryClient.ReserveBurnRecords(s.ctx, &types.QueryReserveBurnRecordsRequest{Pagination: &query.PageRequest{Limit: 2, CountTotal: true}})
	s.Require().NoError(err)
	s.Require().Len(page1.Records, 2)
	s.Require().Equal(uint64(3), page1.Pagination.Total)
	s.Require().Equal(testFirstSeq, page1.Records[0].Seq)
	page2, err := s.queryClient.ReserveBurnRecords(s.ctx, &types.QueryReserveBurnRecordsRequest{Pagination: &query.PageRequest{Key: page1.Pagination.NextKey}})
	s.Require().NoError(err)
	s.Require().Len(page2.Records, 1)
	s.Require().Equal(testFirstSeq+2, page2.Records[0].Seq)

	summary, err := s.queryClient.SupplySummary(s.ctx, &types.QuerySupplySummaryRequest{})
	s.Require().NoError(err)
	bankSupply := s.app.BankKeeper.GetSupply(s.ctx, s.bondDenom).Amount
	burnAddrBalance := s.app.BankKeeper.GetBalance(s.ctx, types.BurnAddress(), s.bondDenom).Amount
	s.Require().Equal(s.bondDenom, summary.Denom)
	s.Require().Equal(bankSupply, summary.TotalSupply)
	s.Require().Equal(types.BurnAddress().String(), summary.BurnAddress)
	s.Require().Equal(burnAddrBalance, summary.BurnAddressBalance)
	s.Require().Equal(bankSupply.Sub(burnAddrBalance), summary.EffectiveSupply)
	s.Require().Equal(cfg.MaxSupplyAnchor, *summary.MaxSupplyAnchor)
	s.Require().Equal(cfg.MaxSupplyAnchor.Sub(perBurn.MulRaw(3)), *summary.MaxSupply)
	s.Require().True(summary.MaxSupply.Sub(summary.EffectiveSupply).Equal(*summary.Headroom), "headroom %s", summary.Headroom)
	s.Require().Equal(status.Escrow, summary.ReserveEscrow)
	s.Require().Equal(perBurn.MulRaw(3), summary.TotalReserveBurned)

	total, err := s.queryClient.TotalSupply(s.ctx, &types.SupplyRequest{})
	s.Require().NoError(err)
	s.Require().Equal(bankSupply, total.Supply.AmountOf(s.bondDenom))
}

func (s *KeeperSuite) TestGenesisRoundTrip() {
	perBurn := math.NewInt(1_000)
	cfg := s.seedConfig(perBurn, perBurn.MulRaw(5), math.NewInt(3))
	s.beginBlock(s.at(testFirstSeq + 1))

	exported, err := s.keeper.ExportGenesis(s.ctx)
	s.Require().NoError(err)
	s.Require().NoError(exported.Validate())
	s.Require().Equal(cfg, *exported.BurnConfig)
	s.Require().Equal(testFirstSeq+2, exported.NextBurnSeq)
	s.Require().Equal(perBurn.MulRaw(2), exported.TotalBurned)
	s.Require().Len(exported.BurnRecords, 2)

	// Import into a fresh store holding the same escrow balance.
	escrow := s.escrow()
	s.SetupTest()
	s.Require().NoError(testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, types.ReserveBurnAccount, s.bond(escrow)))
	s.Require().NoError(s.keeper.InitGenesis(s.ctx, *exported))
	reexported, err := s.keeper.ExportGenesis(s.ctx)
	s.Require().NoError(err)
	s.Require().Equal(exported, reexported)

	// Hand-built genesis that InitChain would otherwise accept unvalidated.
	for name, mutate := range map[string]func(*types.GenesisState){
		"first seq after last seq": func(g *types.GenesisState) { g.BurnConfig.FirstSeq = g.BurnConfig.LastSeq + 1 },
		"last seq at uint32 max":   func(g *types.GenesisState) { g.BurnConfig.LastSeq = ^uint32(0) },
		"slots above the cap": func(g *types.GenesisState) {
			g.BurnConfig.LastSeq = g.BurnConfig.FirstSeq + uint32(types.MaxBurnSlots)
		},
		"period above ten years": func(g *types.GenesisState) { g.BurnConfig.PeriodSeconds = types.MaxPeriodSeconds + 1 },
	} {
		s.SetupTest()
		bad := *exported
		cfg := *exported.BurnConfig
		bad.BurnConfig = &cfg
		mutate(&bad)
		s.Require().ErrorContains(s.keeper.InitGenesis(s.ctx, bad), "invalid supply genesis", name)
		_, found, err := s.keeper.GetBurnConfig(s.ctx)
		s.Require().NoError(err)
		s.Require().False(found, name)
	}

	// An escrow that does not match the accounting is rejected.
	s.SetupTest()
	s.Require().NoError(testutil.FundModuleAccount(s.ctx, s.app.BankKeeper, types.ReserveBurnAccount, s.bond(escrow.AddRaw(1))))
	s.Require().ErrorContains(s.keeper.InitGenesis(s.ctx, *exported), "must equal prefunded + swept")
}

func (s *KeeperSuite) TestInitGenesisAcceptsPreV9EmptyGenesis() {
	var gs types.GenesisState
	s.Require().NoError(s.app.AppCodec().UnmarshalJSON([]byte(`{}`), &gs))
	s.Require().True(gs.TotalBurned.IsNil())
	s.Require().NoError(s.keeper.InitGenesis(s.ctx, gs))
	_, found, err := s.keeper.GetBurnConfig(s.ctx)
	s.Require().NoError(err)
	s.Require().False(found)

	exported, err := s.keeper.ExportGenesis(s.ctx)
	s.Require().NoError(err)
	s.Require().Equal(types.DefaultGenesis(), exported)
}

func (s *KeeperSuite) TestMigrate1to2DeletesVestingAccounts() {
	store := runtime.NewKVStoreService(s.app.GetKey(types.StoreKey)).OpenKVStore(s.ctx)
	s.Require().NoError(store.Set(types.VestingAccountsKey, []byte{0x0a, 0x01, 0x61}))

	s.Require().NoError(keeper.NewMigrator(s.keeper).Migrate1to2(s.ctx))
	has, err := store.Has(types.VestingAccountsKey)
	s.Require().NoError(err)
	s.Require().False(has)
}

func (s *KeeperSuite) TestSetBurnStateRejectsMissingAnchor() {
	cfg := types.BurnConfig{
		TotalToBurn: math.NewInt(40), AmountPerBurn: math.NewInt(1), FirstSeq: 1, LastSeq: 40,
		PeriodSeconds: 1, ReserveAddress: sdk.AccAddress("reserve_address_____").String(),
		MaxSupplyAnchor: math.ZeroInt(), Prefunded: math.ZeroInt(), Swept: math.ZeroInt(),
	}
	s.Require().ErrorContains(s.keeper.SetBurnState(s.ctx, cfg), "max_supply_anchor")
	_, found, err := s.keeper.GetBurnConfig(s.ctx)
	s.Require().NoError(err)
	s.Require().False(found)
}
