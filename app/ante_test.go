package app_test

import (
	"math/rand"

	"github.com/crypto-org-chain/chain-main/v8/testutil"

	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	banktestutil "github.com/cosmos/cosmos-sdk/x/bank/testutil"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

func (suite *AppTestSuite) TestAnteHandlerRejectsNonBondFeeDenomsInDeliverTx() {
	ctx := suite.ctx.WithChainID(testutil.ChainID).WithIsCheckTx(false)
	bondDenom, err := suite.app.StakingKeeper.BondDenom(ctx)
	suite.Require().NoError(err)
	const otherDenom = "ibc/junk"

	priv := secp256k1.GenPrivKey()
	addr := sdk.AccAddress(priv.PubKey().Address())
	suite.app.AccountKeeper.SetAccount(ctx, suite.app.AccountKeeper.NewAccountWithAddress(ctx, addr))
	funds := sdk.NewCoins(sdk.NewInt64Coin(bondDenom, 1_000_000), sdk.NewInt64Coin(otherDenom, 1_000_000))
	suite.Require().NoError(banktestutil.FundAccount(ctx, suite.app.BankKeeper, addr, funds))

	testCases := []struct {
		name    string
		fee     sdk.Coins
		wantErr bool
	}{
		{"bond denom only", sdk.NewCoins(sdk.NewInt64Coin(bondDenom, 100)), false},
		{"other denom only", sdk.NewCoins(sdk.NewInt64Coin(otherDenom, 100)), true},
		{"bond denom plus other denom", sdk.NewCoins(sdk.NewInt64Coin(bondDenom, 100), sdk.NewInt64Coin(otherDenom, 1)), true},
	}

	for _, tc := range testCases {
		suite.Run(tc.name, func() {
			acc := suite.app.AccountKeeper.GetAccount(ctx, addr)
			msg := banktypes.NewMsgSend(addr, addr, sdk.NewCoins(sdk.NewInt64Coin(bondDenom, 1)))
			tx, err := simtestutil.GenSignedMockTx(rand.New(rand.NewSource(1)), suite.app.TxConfig(), []sdk.Msg{msg}, tc.fee,
				simtestutil.DefaultGenTxGas, testutil.ChainID, []uint64{acc.GetAccountNumber()}, []uint64{acc.GetSequence()}, priv)
			suite.Require().NoError(err)

			_, err = suite.app.AnteHandler()(ctx, tx, false)
			if tc.wantErr {
				suite.Require().ErrorIs(err, sdkerrors.ErrInvalidCoins)
			} else {
				suite.Require().NoError(err)
			}
		})
	}
}
