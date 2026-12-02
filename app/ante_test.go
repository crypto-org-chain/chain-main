package app_test

import (
	"github.com/crypto-org-chain/chain-main/v8/app"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
)

func (suite *AppTestSuite) TestBondDenomFeeDecorator() {
	bondDenom, err := suite.app.StakingKeeper.BondDenom(suite.ctx)
	suite.Require().NoError(err)

	decorator := app.NewBondDenomFeeDecorator(suite.app.StakingKeeper)
	next := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return ctx, nil }

	testCases := []struct {
		name    string
		fee     sdk.Coins
		wantErr bool
	}{
		{"no fee", sdk.NewCoins(), false},
		{"bond denom only", sdk.NewCoins(sdk.NewCoin(bondDenom, math.NewInt(100))), false},
		{"other denom only", sdk.NewCoins(sdk.NewCoin("ibc/junk", math.NewInt(100))), true},
		{"bond denom plus other denom", sdk.NewCoins(sdk.NewCoin(bondDenom, math.NewInt(100)), sdk.NewCoin("ibc/junk", math.NewInt(1))), true},
	}

	for _, tc := range testCases {
		for _, checkTx := range []bool{true, false} {
			builder := suite.app.TxConfig().NewTxBuilder()
			builder.SetFeeAmount(tc.fee)

			_, err := decorator.AnteHandle(suite.ctx.WithIsCheckTx(checkTx), builder.GetTx(), false, next)
			if tc.wantErr {
				suite.Require().ErrorIs(err, sdkerrors.ErrInvalidCoins, "%s, checkTx=%v", tc.name, checkTx)
			} else {
				suite.Require().NoError(err, "%s, checkTx=%v", tc.name, checkTx)
			}
		}
	}
}
