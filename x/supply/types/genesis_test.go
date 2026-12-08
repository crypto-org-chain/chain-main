package types_test

import (
	"testing"
	"time"

	"github.com/crypto-org-chain/chain-main/v8/x/supply/types"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func mainnetConfig() types.BurnConfig {
	return types.BurnConfig{
		TotalToBurn:     math.NewIntWithDecimal(5, 18),
		AmountPerBurn:   math.NewIntWithDecimal(125, 15),
		FirstSeq:        21,
		LastSeq:         60,
		ScheduleStart:   1742267037,
		PeriodSeconds:   2628000,
		ReserveAddress:  sdk.AccAddress("reserve_address_____").String(),
		MaxSupplyAnchor: math.NewIntWithDecimal(9871, 15),
		Prefunded:       math.NewInt(449999999999999986),
		Swept:           math.NewInt(4550000000000000014),
	}
}

func TestMainnetSchedule(t *testing.T) {
	cfg := mainnetConfig()
	require.NoError(t, cfg.Validate())

	slots := int64(cfg.LastSeq - cfg.FirstSeq + 1)
	require.Equal(t, cfg.TotalToBurn, cfg.AmountPerBurn.MulRaw(slots), "40 burns sum to 50B CRO")
	require.True(t, cfg.FundingShortfall().IsZero())
	require.Equal(t, cfg.TotalToBurn, cfg.TotalEscrowed())

	require.Equal(t, time.Date(2026, 12, 16, 21, 3, 57, 0, time.UTC), time.Unix(cfg.DueTime(21), 0).UTC())
	require.Equal(t, time.Date(2027, 1, 16, 7, 3, 57, 0, time.UTC), time.Unix(cfg.DueTime(22), 0).UTC())
	for k := cfg.FirstSeq; k <= cfg.LastSeq; k++ {
		require.Equal(t, cfg.ScheduleStart+int64(k)*cfg.PeriodSeconds, cfg.DueTime(k))
	}
	require.Equal(t, cfg.MaxSupplyAnchor.Sub(cfg.TotalToBurn), cfg.MaxSupply(cfg.TotalToBurn))
}

func TestFundingShortfallNeverNegative(t *testing.T) {
	cfg := mainnetConfig()
	cfg.Prefunded = cfg.Prefunded.Add(math.NewIntWithDecimal(1, 18))
	require.True(t, cfg.FundingShortfall().IsZero())

	cfg.Prefunded = math.ZeroInt()
	require.Equal(t, math.NewInt(449999999999999986), cfg.FundingShortfall())
}

func TestBurnConfigValidate(t *testing.T) {
	testCases := []struct {
		name    string
		modify  func(*types.BurnConfig)
		wantErr string
	}{
		{name: "valid", modify: func(*types.BurnConfig) {}},
		{name: "nil anchor", modify: func(c *types.BurnConfig) { c.MaxSupplyAnchor = math.Int{} }, wantErr: "max_supply_anchor"},
		{name: "zero anchor", modify: func(c *types.BurnConfig) { c.MaxSupplyAnchor = math.ZeroInt() }, wantErr: "max_supply_anchor"},
		{name: "zero amount per burn", modify: func(c *types.BurnConfig) { c.AmountPerBurn = math.ZeroInt() }, wantErr: "amount_per_burn"},
		{name: "negative prefunded", modify: func(c *types.BurnConfig) { c.Prefunded = math.NewInt(-1) }, wantErr: "prefunded"},
		{name: "nil swept", modify: func(c *types.BurnConfig) { c.Swept = math.Int{} }, wantErr: "swept"},
		{name: "first after last", modify: func(c *types.BurnConfig) { c.FirstSeq = 61 }, wantErr: "first_seq"},
		{name: "last seq at max", modify: func(c *types.BurnConfig) { c.LastSeq = ^uint32(0) }, wantErr: "last_seq"},
		{name: "zero period", modify: func(c *types.BurnConfig) { c.PeriodSeconds = 0 }, wantErr: "period_seconds"},
		{name: "period above ten years", modify: func(c *types.BurnConfig) { c.PeriodSeconds = types.MaxPeriodSeconds + 1 }, wantErr: "period_seconds"},
		{name: "period at ten years", modify: func(c *types.BurnConfig) { c.PeriodSeconds = types.MaxPeriodSeconds }},
		{name: "negative schedule start", modify: func(c *types.BurnConfig) { c.ScheduleStart = -1 }, wantErr: "schedule_start"},
		{name: "schedule start past 2100", modify: func(c *types.BurnConfig) { c.ScheduleStart = types.MaxScheduleStart + 1 }, wantErr: "schedule_start"},
		{name: "widest and latest schedule is accepted", modify: func(c *types.BurnConfig) {
			c.ScheduleStart, c.PeriodSeconds = types.MaxScheduleStart, types.MaxPeriodSeconds
			c.LastSeq = ^uint32(0) - 1
			c.FirstSeq = c.LastSeq - uint32(types.MaxBurnSlots) + 1
			c.TotalToBurn = c.AmountPerBurn.MulRaw(int64(types.MaxBurnSlots))
		}},
		{name: "one slot above the cap", modify: func(c *types.BurnConfig) {
			c.FirstSeq, c.LastSeq = 0, uint32(types.MaxBurnSlots)
		}, wantErr: "burn schedule has 10001 slots"},
		{name: "first to last uint32", modify: func(c *types.BurnConfig) {
			c.FirstSeq, c.LastSeq = 0, ^uint32(0)-1
		}, wantErr: "burn schedule has"},
		{name: "bad reserve address", modify: func(c *types.BurnConfig) { c.ReserveAddress = "nope" }, wantErr: "reserve_address"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := mainnetConfig()
			tc.modify(&cfg)
			err := cfg.Validate()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestGenesisValidate(t *testing.T) {
	record := func(seq uint32, burned int64) types.BurnRecord {
		return types.BurnRecord{Seq: seq, DueAmount: math.NewInt(burned), BurnedAmount: math.NewInt(burned), MaxSupplyAfter: math.OneInt(), EscrowAfter: math.ZeroInt()}
	}
	valid := func() types.GenesisState {
		cfg := mainnetConfig()
		return types.GenesisState{
			BurnConfig:  &cfg,
			NextBurnSeq: 23,
			TotalBurned: math.NewInt(30),
			BurnRecords: []types.BurnRecord{record(21, 10), record(22, 20)},
		}
	}

	testCases := []struct {
		name    string
		modify  func(*types.GenesisState)
		wantErr string
	}{
		{name: "valid", modify: func(*types.GenesisState) {}},
		{name: "default", modify: func(g *types.GenesisState) { *g = *types.DefaultGenesis() }},
		{name: "pre-v9 empty genesis", modify: func(g *types.GenesisState) { *g = types.GenesisState{} }},
		{name: "negative total without config", modify: func(g *types.GenesisState) {
			*g = types.GenesisState{TotalBurned: math.NewInt(-1)}
		}, wantErr: "without a burn_config"},
		{name: "nil total with config", modify: func(g *types.GenesisState) { g.TotalBurned = math.Int{} }, wantErr: "total_burned"},
		{name: "schedule complete", modify: func(g *types.GenesisState) { g.NextBurnSeq = 61 }},
		{name: "progress without config", modify: func(g *types.GenesisState) { g.BurnConfig = nil }, wantErr: "without a burn_config"},
		{name: "config without anchor", modify: func(g *types.GenesisState) { g.BurnConfig.MaxSupplyAnchor = math.ZeroInt() }, wantErr: "max_supply_anchor"},
		{name: "next seq below first", modify: func(g *types.GenesisState) { g.NextBurnSeq = 20 }, wantErr: "next_burn_seq"},
		{name: "next seq past end", modify: func(g *types.GenesisState) { g.NextBurnSeq = 62 }, wantErr: "next_burn_seq"},
		{name: "record at next seq", modify: func(g *types.GenesisState) { g.NextBurnSeq = 22 }, wantErr: "burn record seq"},
		{name: "duplicate record", modify: func(g *types.GenesisState) {
			g.BurnRecords = []types.BurnRecord{record(21, 15), record(21, 15)}
		}, wantErr: "duplicate"},
		{name: "total does not match records", modify: func(g *types.GenesisState) { g.TotalBurned = math.NewInt(31) }, wantErr: "sum of burn records"},
		{name: "negative total", modify: func(g *types.GenesisState) { g.TotalBurned = math.NewInt(-1) }, wantErr: "total_burned"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			g := valid()
			tc.modify(&g)
			err := g.Validate()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestDueTimeBoundsCannotOverflow(t *testing.T) {
	cfg := mainnetConfig()
	cfg.ScheduleStart, cfg.PeriodSeconds = types.MaxScheduleStart, types.MaxPeriodSeconds
	last := cfg.DueTime(^uint32(0) - 1)
	require.Positive(t, last)
	require.Greater(t, last, cfg.DueTime(^uint32(0)-2))
}

func TestBurnAddressIsAllZero(t *testing.T) {
	require.Equal(t, make([]byte, 20), []byte(types.BurnAddress()))
}
