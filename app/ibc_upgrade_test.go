package app_test

import (
	"time"

	"github.com/cometbft/cometbft/crypto"
	"github.com/cometbft/cometbft/crypto/ed25519"
	"github.com/crypto-org-chain/chain-main/v8/app"
	transfertypes "github.com/lfdt-ibc/ibc-go/v11/modules/apps/transfer/types"
	clienttypes "github.com/lfdt-ibc/ibc-go/v11/modules/core/02-client/types"
	clientv2types "github.com/lfdt-ibc/ibc-go/v11/modules/core/02-client/v2/types"
	channelmigrationsv11 "github.com/lfdt-ibc/ibc-go/v11/modules/core/04-channel/migrations/v11"
	channelv2types "github.com/lfdt-ibc/ibc-go/v11/modules/core/04-channel/v2/types"
	hostv2 "github.com/lfdt-ibc/ibc-go/v11/modules/core/24-host/v2"
	ibcexported "github.com/lfdt-ibc/ibc-go/v11/modules/core/exported"
	ibctesting "github.com/lfdt-ibc/ibc-go/v11/testing"

	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
)

func (suite *AppTestSuite) TestV9UpgradeMigratesIBCChannels() {
	testCases := []struct {
		name     string
		malleate func(ctx sdk.Context, chainApp *app.ChainApp, endpoint *ibctesting.Endpoint)
		expErr   string
	}{
		{
			name: "v10 channel layout is migrated",
			malleate: func(ctx sdk.Context, chainApp *app.ChainApp, endpoint *ibctesting.Endpoint) {
				portID, channelID := endpoint.ChannelConfig.PortID, endpoint.ChannelID
				store := runtime.NewKVStoreService(chainApp.GetKey(ibcexported.StoreKey)).OpenKVStore(ctx)
				seq, ok := chainApp.IBCKeeper.ChannelKeeper.GetNextSequenceSend(ctx, portID, channelID)
				suite.Require().True(ok)
				suite.Require().NoError(store.Delete(hostv2.NextSequenceSendKey(channelID)))
				suite.Require().NoError(store.Set(channelmigrationsv11.NextSequenceSendV1Key(portID, channelID), sdk.Uint64ToBigEndian(seq)))
				chainApp.IBCKeeper.ClientKeeper.ClientStore(ctx, channelID).Delete(clientv2types.CounterpartyKey())
				suite.Require().NoError(store.Delete(channelv2types.AliasKey(channelID)))
			},
		},
		{
			name:     "channel without a v1 send sequence fails the upgrade",
			malleate: func(sdk.Context, *app.ChainApp, *ibctesting.Endpoint) {},
			expErr:   "has no v1 next send sequence",
		},
	}

	for _, tc := range testCases {
		suite.Run(tc.name, func() {
			chainApp, path := suite.newTransferPath([]crypto.PrivKey{ed25519.GenPrivKey()})
			endpoint := path.EndpointA
			timeout := path.EndpointB.Chain.GetTimeoutHeight()
			suite.Require().NoError(path.RelayPacket(suite.transfer(endpoint, timeout)))

			ctx := endpoint.Chain.GetContext()
			tc.malleate(ctx, chainApp, endpoint)
			err := chainApp.UpgradeKeeper.ApplyUpgrade(ctx, upgradetypes.Plan{Name: app.UpgradeV9PlanName, Height: ctx.BlockHeight()})

			seq, ok := chainApp.IBCKeeper.ChannelKeeperV2.GetNextSequenceSend(ctx, endpoint.ChannelID)
			suite.Require().True(ok)
			suite.Require().Equal(uint64(2), seq)
			if tc.expErr != "" {
				suite.Require().ErrorContains(err, tc.expErr)
				return
			}
			suite.Require().NoError(err)
			store := runtime.NewKVStoreService(chainApp.GetKey(ibcexported.StoreKey)).OpenKVStore(ctx)
			v1Seq, err := store.Get(channelmigrationsv11.NextSequenceSendV1Key(endpoint.ChannelConfig.PortID, endpoint.ChannelID))
			suite.Require().NoError(err)
			suite.Require().Nil(v1Seq)
			clientID, ok := chainApp.IBCKeeper.ChannelKeeperV2.GetClientForAlias(ctx, endpoint.ChannelID)
			suite.Require().True(ok)
			suite.Require().Equal(endpoint.ClientID, clientID)
			_, ok = chainApp.IBCKeeper.ClientV2Keeper.GetClientCounterparty(ctx, endpoint.ChannelID)
			suite.Require().True(ok)

			// IBC v2 has no router: the msg server panics on the nil router, and baseapp recovers and reverts the tx.
			v2Timeout := uint64(endpoint.Chain.GetContext().BlockTime().Add(time.Hour).Unix())
			aliased := transfertypes.NewMsgTransferAliased(
				endpoint.ChannelConfig.PortID, endpoint.ChannelID, ibctesting.TestCoin,
				endpoint.Chain.SenderAccount.GetAddress().String(), path.EndpointB.Chain.SenderAccount.GetAddress().String(), clienttypes.ZeroHeight(), v2Timeout, "",
			)
			_, err = endpoint.Chain.SendMsgs(aliased)
			suite.Require().ErrorContains(err, "recovered")
			ctx = endpoint.Chain.GetContext()
			seq, ok = chainApp.IBCKeeper.ChannelKeeperV2.GetNextSequenceSend(ctx, endpoint.ChannelID)
			suite.Require().True(ok)
			suite.Require().Equal(uint64(2), seq)

			packet := suite.transfer(endpoint, timeout)
			suite.Require().Equal(seq, packet.Sequence)
			suite.Require().NoError(path.RelayPacket(packet))
		})
	}
}
