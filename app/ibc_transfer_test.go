package app_test

import (
	"encoding/json"

	"github.com/cometbft/cometbft/crypto"
	"github.com/cometbft/cometbft/crypto/ed25519"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/crypto-org-chain/chain-main/v8/app"
	"github.com/crypto-org-chain/chain-main/v8/testutil"
	transfertypes "github.com/lfdt-ibc/ibc-go/v11/modules/apps/transfer/types"
	clienttypes "github.com/lfdt-ibc/ibc-go/v11/modules/core/02-client/types"
	channeltypes "github.com/lfdt-ibc/ibc-go/v11/modules/core/04-channel/types"
	ibctesting "github.com/lfdt-ibc/ibc-go/v11/testing"

	"cosmossdk.io/log/v2"

	"github.com/cosmos/cosmos-sdk/client/flags"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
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

// newTransferPath opens a transfer channel from a ChainApp to a counterparty chain signed by counterpartyKeys.
func (suite *AppTestSuite) newTransferPath(counterpartyKeys []crypto.PrivKey) (*app.ChainApp, *ibctesting.Path) {
	t := suite.T()
	coord := &ibctesting.Coordinator{T: t, CurrentTime: fixtureTrustedTime, Chains: make(map[string]*ibctesting.TestChain)}

	var chainApp *app.ChainApp
	chain := ibctesting.NewCustomAppTestChain(t, coord, testutil.ChainID, func() (ibctesting.TestingApp, map[string]json.RawMessage) {
		chainApp = app.New(log.NewNopLogger(), dbm.NewMemDB(), true, simtestutil.AppOptionsMap{flags.FlagHome: t.TempDir()})
		return ibcTestingApp{chainApp}, chainApp.DefaultGenesis()
	})
	valSet, signers := validatorSet(counterpartyKeys)
	counterparty := ibctesting.NewTestChainWithValSet(t, coord, counterpartyChainID, valSet, signers)
	coord.Chains[chain.ChainID] = chain
	coord.Chains[counterparty.ChainID] = counterparty

	path := ibctesting.NewTransferPath(chain, counterparty)
	path.Setup()
	return chainApp, path
}

// transfer sends TestCoin from the sender account of from's chain to the sender account of its counterparty.
func (suite *AppTestSuite) transfer(from *ibctesting.Endpoint, timeoutHeight clienttypes.Height) channeltypes.Packet {
	suite.T().Helper()
	msg := transfertypes.NewMsgTransfer(
		from.ChannelConfig.PortID, from.ChannelID, ibctesting.TestCoin,
		from.Chain.SenderAccount.GetAddress().String(), from.Counterparty.Chain.SenderAccount.GetAddress().String(), timeoutHeight, 0, "",
	)
	res, err := from.Chain.SendMsgs(msg)
	suite.Require().NoError(err)
	packet, err := ibctesting.ParseV1PacketFromEvents(res.Events)
	suite.Require().NoError(err)
	return packet
}

func (suite *AppTestSuite) TestTransferTimeoutBeyondCounterpartyRevision() {
	chainApp, path := suite.newTransferPath([]crypto.PrivKey{ed25519.GenPrivKey()})
	endpoint := path.EndpointA
	user := endpoint.Chain.SenderAccount.GetAddress()
	before := chainApp.BankKeeper.GetBalance(endpoint.Chain.GetContext(), user, ibctesting.TestCoin.Denom)

	// The escrow would stay locked until the counterparty reaches that revision (cosmos/ibc-go#9033).
	unreachableTimeout := clienttypes.NewHeight(endpoint.GetClientLatestHeight().GetRevisionNumber()+1, 1)
	_, err := endpoint.Chain.SendMsgs(transfertypes.NewMsgTransfer(
		endpoint.ChannelConfig.PortID, endpoint.ChannelID, ibctesting.TestCoin,
		user.String(), path.EndpointB.Chain.SenderAccount.GetAddress().String(), unreachableTimeout, 0, "",
	))
	suite.Require().ErrorContains(err, "cannot exceed the counterparty client's current revision number")
	suite.Require().Equal(before, chainApp.BankKeeper.GetBalance(endpoint.Chain.GetContext(), user, ibctesting.TestCoin.Denom))
}
