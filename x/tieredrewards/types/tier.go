package types

import (
	"fmt"

	"cosmossdk.io/math"
)

// Validate performs basic validation of a Tier.
func (t Tier) Validate() error {
	if t.Id == 0 {
		return ErrInvalidTierID
	}

	if t.ExitDuration <= 0 {
		return fmt.Errorf("exit duration must be positive")
	}

	if t.BonusApy.IsNil() {
		return fmt.Errorf("bonus apy cannot be nil")
	}

	if t.BonusApy.IsNegative() {
		return fmt.Errorf("bonus apy cannot be negative: %s", t.BonusApy)
	}

	// Bonuses are paid from the rewards pool; a high APY drains it quickly.
	if t.BonusApy.GT(MaxRewardsRate()) {
		return fmt.Errorf("bonus apy must not exceed %s: got %s", MaxRewardsRate(), t.BonusApy)
	}

	if t.MinLockAmount.IsNil() {
		return fmt.Errorf("min lock amount cannot be nil")
	}

	if t.MinLockAmount.IsNegative() {
		return fmt.Errorf("min lock amount cannot be negative: %s", t.MinLockAmount)
	}

	return nil
}

func (t Tier) IsCloseOnly() bool {
	return t.CloseOnly
}

func (t Tier) MeetsMinLockRequirement(amount math.Int) bool {
	return amount.GTE(t.MinLockAmount)
}
