package types

import (
	"fmt"

	sdkmath "cosmossdk.io/math"
)

const (
	// DefaultBlocksPerYear is the value x/mint used before it was removed.
	DefaultBlocksPerYear uint64 = 6_311_520

	// MinBlocksPerYear bounds the per-block base reward at 2× the default for a given rate.
	MinBlocksPerYear uint64 = DefaultBlocksPerYear / 2

	// MaxBlocksPerYear corresponds to 1-second blocks.
	MaxBlocksPerYear uint64 = 31_536_000
)

// MaxRewardsRate returns the 10% cap on target_base_rewards_rate and tier bonus_apy.
func MaxRewardsRate() sdkmath.LegacyDec {
	return sdkmath.LegacyNewDecWithPrec(10, 2)
}

func NewParams(targetBaseRewardsRate sdkmath.LegacyDec, blocksPerYear uint64) Params {
	return Params{
		TargetBaseRewardsRate: targetBaseRewardsRate,
		BlocksPerYear:         blocksPerYear,
	}
}

func DefaultParams() Params {
	return NewParams(sdkmath.LegacyZeroDec(), DefaultBlocksPerYear)
}

func (p Params) Validate() error {
	if err := validateTargetBaseRewardsRate(p.TargetBaseRewardsRate); err != nil {
		return err
	}
	return validateBlocksPerYear(p.BlocksPerYear)
}

func validateTargetBaseRewardsRate(v sdkmath.LegacyDec) error {
	if v.IsNil() {
		return fmt.Errorf("target base rewards rate cannot be nil")
	}

	if v.IsNegative() {
		return fmt.Errorf("target base rewards rate cannot be negative: %s", v)
	}

	// The rewards pool funds base rewards in BeginBlock; a high rate drains it quickly.
	if v.GT(MaxRewardsRate()) {
		return fmt.Errorf("target base rewards rate must not exceed %s: got %s", MaxRewardsRate(), v)
	}

	return nil
}

func validateBlocksPerYear(v uint64) error {
	if v < MinBlocksPerYear || v > MaxBlocksPerYear {
		return fmt.Errorf("blocks per year must be within [%d, %d]: got %d", MinBlocksPerYear, MaxBlocksPerYear, v)
	}
	return nil
}
