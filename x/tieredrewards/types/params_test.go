package types_test

import (
	"math"
	"testing"

	"github.com/crypto-org-chain/chain-main/v8/x/tieredrewards/types"
	"github.com/stretchr/testify/require"

	sdkmath "cosmossdk.io/math"
)

func TestParams_Validate(t *testing.T) {
	t.Parallel()

	const errRateCap = "must not exceed"
	const errBlocksPerYear = "blocks per year must be within"
	rate := func(r sdkmath.LegacyDec) types.Params { return types.NewParams(r, types.DefaultBlocksPerYear) }
	bpy := func(n uint64) types.Params { return types.NewParams(sdkmath.LegacyNewDecWithPrec(3, 2), n) }

	tests := []struct {
		name        string
		params      types.Params
		errContains string
	}{
		{name: "valid zero rate", params: rate(sdkmath.LegacyZeroDec())},
		{name: "valid 3% rate", params: rate(sdkmath.LegacyNewDecWithPrec(3, 2))},
		{name: "valid 10% rate", params: rate(sdkmath.LegacyNewDecWithPrec(10, 2))},
		{name: "rate just above 10%", params: rate(sdkmath.LegacyNewDecWithPrec(100001, 6)), errContains: errRateCap},
		{name: "rate of 100%", params: rate(sdkmath.LegacyOneDec()), errContains: errRateCap},
		{name: "rate far above 100%", params: rate(sdkmath.LegacyNewDec(10)), errContains: errRateCap},
		{name: "negative rate", params: rate(sdkmath.LegacyNewDec(-1)), errContains: "negative"},
		{name: "nil rate", params: types.Params{BlocksPerYear: types.DefaultBlocksPerYear}, errContains: "nil"},
		{name: "blocks per year zero", params: bpy(0), errContains: errBlocksPerYear},
		{name: "blocks per year one", params: bpy(1), errContains: errBlocksPerYear},
		{name: "blocks per year below floor", params: bpy(types.MinBlocksPerYear - 1), errContains: errBlocksPerYear},
		{name: "blocks per year at floor", params: bpy(types.MinBlocksPerYear)},
		{name: "blocks per year default", params: bpy(types.DefaultBlocksPerYear)},
		{name: "blocks per year at ceiling", params: bpy(types.MaxBlocksPerYear)},
		{name: "blocks per year above ceiling", params: bpy(types.MaxBlocksPerYear + 1), errContains: errBlocksPerYear},
		{name: "blocks per year above MaxInt64", params: bpy(math.MaxInt64 + 1), errContains: errBlocksPerYear},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.params.Validate()
			if tt.errContains == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.errContains)
		})
	}
}

func TestDefaultParams(t *testing.T) {
	params := types.DefaultParams()
	require.True(t, params.TargetBaseRewardsRate.IsZero())
	require.Equal(t, uint64(6_311_520), params.BlocksPerYear)
	require.Equal(t, params.BlocksPerYear/2, types.MinBlocksPerYear)
	require.NoError(t, params.Validate())
}
