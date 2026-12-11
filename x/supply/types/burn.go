package types

import (
	"errors"
	"fmt"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

const (
	// MaxPeriodSeconds is ten years.
	MaxPeriodSeconds int64 = 10 * 365 * 24 * 3600
	// MaxScheduleStart is 2100-01-01 00:00:00 UTC.
	MaxScheduleStart int64 = 4102444800
	// MaxBurnSlots bounds the schedule the ReserveBurnStatus query builds; mainnet has 40.
	MaxBurnSlots uint64 = 10_000
)

// DueTime returns the unix time schedule slot seq is due.
func (c BurnConfig) DueTime(seq uint32) int64 {
	return c.ScheduleStart + int64(seq)*c.PeriodSeconds
}

// TotalEscrowed returns prefunded + swept.
func (c BurnConfig) TotalEscrowed() math.Int {
	return c.Prefunded.Add(c.Swept)
}

// FundingShortfall returns max(0, total_to_burn − total_escrowed).
func (c BurnConfig) FundingShortfall() math.Int {
	return math.MaxInt(math.ZeroInt(), c.TotalToBurn.Sub(c.TotalEscrowed()))
}

// MaxSupply returns max_supply_anchor − totalBurned.
func (c BurnConfig) MaxSupply(totalBurned math.Int) math.Int {
	return c.MaxSupplyAnchor.Sub(totalBurned)
}

// Validate checks the configuration is complete and consistent.
func (c BurnConfig) Validate() error {
	for _, f := range []struct {
		name string
		v    math.Int
	}{
		{name: "total_to_burn", v: c.TotalToBurn},
		{name: "prefunded", v: c.Prefunded},
		{name: "swept", v: c.Swept},
	} {
		if f.v.IsNil() || f.v.IsNegative() {
			return fmt.Errorf("%s must be non-negative: %s", f.name, f.v)
		}
	}
	if c.AmountPerBurn.IsNil() || !c.AmountPerBurn.IsPositive() {
		return fmt.Errorf("amount_per_burn must be positive: %s", c.AmountPerBurn)
	}
	// The cap check would read a missing anchor as zero and halt the chain.
	if c.MaxSupplyAnchor.IsNil() || !c.MaxSupplyAnchor.IsPositive() {
		return fmt.Errorf("max_supply_anchor must be positive: %s", c.MaxSupplyAnchor)
	}
	if c.FirstSeq > c.LastSeq {
		return fmt.Errorf("first_seq %d must not exceed last_seq %d", c.FirstSeq, c.LastSeq)
	}
	if c.LastSeq == ^uint32(0) {
		return errors.New("last_seq must be below the uint32 maximum")
	}
	if slots := uint64(c.LastSeq) - uint64(c.FirstSeq) + 1; slots > MaxBurnSlots {
		return fmt.Errorf("burn schedule has %d slots, more than %d", slots, MaxBurnSlots)
	}
	// Bounds keep schedule_start + seq × period_seconds far from int64 overflow.
	if c.PeriodSeconds <= 0 || c.PeriodSeconds > MaxPeriodSeconds {
		return fmt.Errorf("period_seconds must be within [1, %d]: %d", MaxPeriodSeconds, c.PeriodSeconds)
	}
	if c.ScheduleStart < 0 || c.ScheduleStart > MaxScheduleStart {
		return fmt.Errorf("schedule_start must be within [0, %d]: %d", MaxScheduleStart, c.ScheduleStart)
	}
	if _, err := sdk.AccAddressFromBech32(c.ReserveAddress); err != nil {
		return fmt.Errorf("invalid reserve_address: %w", err)
	}
	return nil
}
