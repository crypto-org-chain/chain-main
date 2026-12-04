package app_test

import (
	transfertypes "github.com/lfdt-ibc/ibc-go/v11/modules/apps/transfer/types"
	clienttypes "github.com/lfdt-ibc/ibc-go/v11/modules/core/02-client/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	signingtypes "github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
)

// Wallets and Ledger sign MsgTransfer as legacy amino JSON, so these bytes must match what v8 (ibc-go v10.5.1) produced.
func (suite *AppTestSuite) TestMsgTransferLegacyAminoSignBytes() {
	const (
		sender   = "cosmos1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqnrql8a"
		receiver = "cosmos1qyqszqgpqyqszqgpqyqszqgpqyqszqgpjnp7du"
	)
	testCases := []struct {
		name     string
		msg      *transfertypes.MsgTransfer
		expBytes string
	}{
		{
			name: "timeout height",
			msg: transfertypes.NewMsgTransfer(
				"transfer", "channel-0", sdk.NewInt64Coin("basecro", 1), sender, receiver, clienttypes.NewHeight(1, 100), 0, "",
			),
			expBytes: `{"account_number":"1","chain_id":"crypto-org-chain-mainnet-1","fee":{"amount":[],"gas":"200000"},"memo":"","msgs":[{"type":"cosmos-sdk/MsgTransfer","value":{"receiver":"cosmos1qyqszqgpqyqszqgpqyqszqgpqyqszqgpjnp7du","sender":"cosmos1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqnrql8a","source_channel":"channel-0","source_port":"transfer","timeout_height":{"revision_height":"100","revision_number":"1"},"token":{"amount":"1","denom":"basecro"}}}],"sequence":"2"}`,
		},
		{
			name: "timeout timestamp and memo",
			msg: transfertypes.NewMsgTransfer(
				"transfer", "channel-0", sdk.NewInt64Coin("basecro", 1), sender, receiver, clienttypes.ZeroHeight(), 1_800_000_000_000_000_000, "memo",
			),
			expBytes: `{"account_number":"1","chain_id":"crypto-org-chain-mainnet-1","fee":{"amount":[],"gas":"200000"},"memo":"","msgs":[{"type":"cosmos-sdk/MsgTransfer","value":{"memo":"memo","receiver":"cosmos1qyqszqgpqyqszqgpqyqszqgpqyqszqgpjnp7du","sender":"cosmos1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqnrql8a","source_channel":"channel-0","source_port":"transfer","timeout_height":{},"timeout_timestamp":"1800000000000000000","token":{"amount":"1","denom":"basecro"}}}],"sequence":"2"}`,
		},
	}
	for _, tc := range testCases {
		suite.Run(tc.name, func() {
			txConfig := suite.app.TxConfig()
			builder := txConfig.NewTxBuilder()
			suite.Require().NoError(builder.SetMsgs(tc.msg))
			builder.SetGasLimit(200_000)

			signBytes, err := authsigning.GetSignBytesAdapter(
				suite.ctx, txConfig.SignModeHandler(), signingtypes.SignMode_SIGN_MODE_LEGACY_AMINO_JSON,
				authsigning.SignerData{Address: sender, ChainID: "crypto-org-chain-mainnet-1", AccountNumber: 1, Sequence: 2},
				builder.GetTx(),
			)
			suite.Require().NoError(err)
			suite.Require().Equal(tc.expBytes, string(signBytes))
		})
	}
}
