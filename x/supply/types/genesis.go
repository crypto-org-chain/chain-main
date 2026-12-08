package types

import (
	"fmt"

	"cosmossdk.io/math"
)

// DefaultGenesis returns the default supply genesis state: no burn configuration.
func DefaultGenesis() *GenesisState {
	return &GenesisState{TotalBurned: math.ZeroInt()}
}

// Validate performs basic genesis state validation returning an error upon any
// failure. The escrow balance is checked against bank state in InitGenesis.
func (gs GenesisState) Validate() error {
	if gs.BurnConfig == nil {
		// A genesis exported before v9 is "supply": {}, which leaves total_burned nil.
		burned := !gs.TotalBurned.IsNil() && !gs.TotalBurned.IsZero()
		if gs.NextBurnSeq != 0 || burned || len(gs.BurnRecords) != 0 {
			return fmt.Errorf("burn progress is set without a burn_config")
		}
		return nil
	}

	if gs.TotalBurned.IsNil() || gs.TotalBurned.IsNegative() {
		return fmt.Errorf("total_burned must be non-negative: %s", gs.TotalBurned)
	}

	cfg := *gs.BurnConfig
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid burn_config: %w", err)
	}
	if gs.NextBurnSeq < cfg.FirstSeq || gs.NextBurnSeq > cfg.LastSeq+1 {
		return fmt.Errorf("next_burn_seq %d must be within [%d, %d]", gs.NextBurnSeq, cfg.FirstSeq, cfg.LastSeq+1)
	}

	seen := make(map[uint32]struct{}, len(gs.BurnRecords))
	sum := math.ZeroInt()
	for _, r := range gs.BurnRecords {
		if r.Seq < cfg.FirstSeq || r.Seq >= gs.NextBurnSeq {
			return fmt.Errorf("burn record seq %d must be within [%d, %d)", r.Seq, cfg.FirstSeq, gs.NextBurnSeq)
		}
		if _, ok := seen[r.Seq]; ok {
			return fmt.Errorf("duplicate burn record seq %d", r.Seq)
		}
		seen[r.Seq] = struct{}{}
		if r.BurnedAmount.IsNil() || r.BurnedAmount.IsNegative() {
			return fmt.Errorf("burn record %d: burned_amount must be non-negative", r.Seq)
		}
		sum = sum.Add(r.BurnedAmount)
	}
	if !sum.Equal(gs.TotalBurned) {
		return fmt.Errorf("total_burned %s does not equal the sum of burn records %s", gs.TotalBurned, sum)
	}
	if gs.TotalBurned.GT(cfg.TotalEscrowed()) {
		return fmt.Errorf("total_burned %s exceeds total escrowed %s", gs.TotalBurned, cfg.TotalEscrowed())
	}
	return nil
}
