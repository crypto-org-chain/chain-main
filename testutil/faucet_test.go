package testutil_test

import (
	"testing"

	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/crypto-org-chain/chain-main/v8/app"
	"github.com/crypto-org-chain/chain-main/v8/testutil"
	"github.com/stretchr/testify/require"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// TestFaucetFunding checks the guarantees unit tests rely on now that the bond denom cannot
// be minted (ADR 008): bond-denom funding moves coins out of the faucet's genesis balance
// without changing bank supply, and other denoms are still minted.
func TestFaucetFunding(t *testing.T) {
	const otherDenom = "ibc/test"
	bond := func(amt int64) sdk.Coin { return sdk.NewInt64Coin(sdk.DefaultBondDenom, amt) }
	moduleAddr := authtypes.NewModuleAddress(distrtypes.ModuleName)

	testCases := []struct {
		name      string
		amounts   sdk.Coins
		toModule  bool
		wantBond  sdkmath.Int
		wantOther sdkmath.Int
	}{
		{name: "bond denom to account", amounts: sdk.NewCoins(bond(1_000)), wantBond: sdkmath.NewInt(1_000), wantOther: sdkmath.ZeroInt()},
		{name: "bond denom to module", amounts: sdk.NewCoins(bond(1_000)), toModule: true, wantBond: sdkmath.NewInt(1_000), wantOther: sdkmath.ZeroInt()},
		{name: "other denom to account", amounts: sdk.NewCoins(sdk.NewInt64Coin(otherDenom, 500)), wantBond: sdkmath.ZeroInt(), wantOther: sdkmath.NewInt(500)},
		{name: "both denoms to module", amounts: sdk.NewCoins(bond(7), sdk.NewInt64Coin(otherDenom, 9)), toModule: true, wantBond: sdkmath.NewInt(7), wantOther: sdkmath.NewInt(9)},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			app := testutil.Setup(false, nil)
			ctx := app.BaseApp.NewContext(false).WithBlockHeader(tmproto.Header{ChainID: testutil.ChainID})
			bk := app.BankKeeper

			bondSupply := bk.GetSupply(ctx, sdk.DefaultBondDenom).Amount
			faucetBefore := bk.GetBalance(ctx, testutil.FaucetAddress(), sdk.DefaultBondDenom).Amount

			recipient := sdk.AccAddress("faucet_recipient____")
			if tc.toModule {
				recipient = moduleAddr
			}
			recipientBond := bk.GetBalance(ctx, recipient, sdk.DefaultBondDenom).Amount

			if tc.toModule {
				require.NoError(t, testutil.FundModuleAccount(ctx, bk, distrtypes.ModuleName, tc.amounts))
			} else {
				require.NoError(t, testutil.FundAccount(ctx, bk, recipient, tc.amounts))
			}

			require.Equal(t, recipientBond.Add(tc.wantBond), bk.GetBalance(ctx, recipient, sdk.DefaultBondDenom).Amount)
			require.Equal(t, tc.wantOther, bk.GetBalance(ctx, recipient, otherDenom).Amount)
			require.Equal(t, bondSupply, bk.GetSupply(ctx, sdk.DefaultBondDenom).Amount, "bond denom must not be minted")
			require.Equal(t, faucetBefore.Sub(tc.wantBond), bk.GetBalance(ctx, testutil.FaucetAddress(), sdk.DefaultBondDenom).Amount)
			require.Equal(t, tc.wantOther, bk.GetSupply(ctx, otherDenom).Amount)
		})
	}
}

func TestFaucetExhausted(t *testing.T) {
	app := testutil.Setup(false, nil)
	ctx := app.BaseApp.NewContext(false).WithBlockHeader(tmproto.Header{ChainID: testutil.ChainID})

	tooMuch := sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, testutil.FaucetGenesisAmount().AddRaw(1)))
	require.Error(t, testutil.FundAccount(ctx, app.BankKeeper, sdk.AccAddress("faucet_recipient____"), tooMuch))
}

func TestSetupRejectsOtherBondDenom(t *testing.T) {
	patch := func(a *app.ChainApp, gs app.GenesisState) app.GenesisState {
		var sg stakingtypes.GenesisState
		a.AppCodec().MustUnmarshalJSON(gs[stakingtypes.ModuleName], &sg)
		sg.Params.BondDenom = "basecro"
		gs[stakingtypes.ModuleName] = a.AppCodec().MustMarshalJSON(&sg)
		return gs
	}
	require.PanicsWithValue(t,
		`test genesis bond denom "basecro" must be "stake", the denom the faucet holds`,
		func() { testutil.Setup(false, patch) })
}
