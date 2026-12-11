package app_test

import (
	"testing"

	"github.com/cosmos/gogoproto/proto"
	"github.com/crypto-org-chain/chain-main/v8/app"
	"github.com/crypto-org-chain/chain-main/v8/testutil"
	legacyparams "github.com/crypto-org-chain/chain-main/v8/x/legacy/params"
	"github.com/stretchr/testify/require"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
)

const legacyParamsTypeURL = "/cosmos.params.v1beta1.ParameterChangeProposal"

// A proposal stored before x/params was removed. Proposal 1 is in the voting
// period and proposal 2 in the deposit period, so a status filter can tell them
// apart.
func storeLegacyParamsProposals(t *testing.T, chainApp *app.ChainApp) (ctx sdk.Context, contentAny *codectypes.Any) {
	t.Helper()
	ctx = chainApp.NewContext(false)
	content := legacyparams.NewParameterChangeProposal(
		"title",
		"description",
		[]legacyparams.ParamChange{
			legacyparams.NewParamChange("staking", "MaxValidators", "100"),
		},
	)
	contentBz, err := proto.Marshal(content)
	require.NoError(t, err)
	// The content Any is built by hand because a cached value bypasses the registry.
	contentAny = &codectypes.Any{TypeUrl: legacyParamsTypeURL, Value: contentBz}

	for id, status := range map[uint64]govv1.ProposalStatus{
		1: govv1.StatusVotingPeriod,
		2: govv1.StatusDepositPeriod,
	} {
		msgAny, err := codectypes.NewAnyWithValue(&govv1.MsgExecLegacyContent{
			Authority: authtypes.NewModuleAddress(govtypes.ModuleName).String(),
			Content:   contentAny,
		})
		require.NoError(t, err)
		require.NoError(t, chainApp.GovKeeper.Proposals.Set(ctx, id, govv1.Proposal{
			Id:       id,
			Messages: []*codectypes.Any{msgAny},
			Status:   status,
		}))
	}
	return ctx, contentAny
}

func TestStoredLegacyParamsProposalDecodes(t *testing.T) {
	chainApp := testutil.Setup(false, nil)
	ctx, contentAny := storeLegacyParamsProposals(t, chainApp)
	expected := legacyparams.NewParameterChangeProposal(
		"title",
		"description",
		[]legacyparams.ParamChange{
			legacyparams.NewParamChange("staking", "MaxValidators", "100"),
		},
	)

	tests := []struct {
		name string
		read func(t *testing.T) *legacyparams.ParameterChangeProposal
	}{
		{
			name: "v1 single proposal query",
			read: func(t *testing.T) *legacyparams.ParameterChangeProposal {
				t.Helper()
				resp, err := govkeeper.NewQueryServer(&chainApp.GovKeeper).Proposal(ctx, &govv1.QueryProposalRequest{ProposalId: 1})
				require.NoError(t, err)
				msg, ok := resp.Proposal.Messages[0].GetCachedValue().(*govv1.MsgExecLegacyContent)
				require.True(t, ok)
				decoded, ok := msg.Content.GetCachedValue().(*legacyparams.ParameterChangeProposal)
				require.True(t, ok)
				return decoded
			},
		},
		{
			name: "v1beta1 proposal content",
			read: func(t *testing.T) *legacyparams.ParameterChangeProposal {
				t.Helper()
				proposal := govv1beta1.Proposal{ProposalId: 1, Content: contentAny}
				require.NoError(t, proposal.UnpackInterfaces(chainApp.InterfaceRegistry()))
				decoded, ok := proposal.GetContent().(*legacyparams.ParameterChangeProposal)
				require.True(t, ok)
				return decoded
			},
		},
		{
			name: "v1 status filtered list query",
			read: func(t *testing.T) *legacyparams.ParameterChangeProposal {
				t.Helper()
				resp, err := govkeeper.NewQueryServer(&chainApp.GovKeeper).Proposals(ctx, &govv1.QueryProposalsRequest{
					ProposalStatus: govv1.StatusVotingPeriod,
				})
				require.NoError(t, err)
				require.Len(t, resp.Proposals, 1)
				require.Equal(t, uint64(1), resp.Proposals[0].Id)
				msg, ok := resp.Proposals[0].Messages[0].GetCachedValue().(*govv1.MsgExecLegacyContent)
				require.True(t, ok)
				decoded, ok := msg.Content.GetCachedValue().(*legacyparams.ParameterChangeProposal)
				require.True(t, ok)
				return decoded
			},
		},
		{
			name: "genesis export",
			read: func(t *testing.T) *legacyparams.ParameterChangeProposal {
				t.Helper()
				genesis, err := chainApp.ModuleManager.ExportGenesisForModules(ctx, chainApp.AppCodec(), []string{govtypes.ModuleName})
				require.NoError(t, err)
				require.Contains(t, string(genesis[govtypes.ModuleName]), legacyParamsTypeURL)

				var state govv1.GenesisState
				chainApp.AppCodec().MustUnmarshalJSON(genesis[govtypes.ModuleName], &state)
				require.Len(t, state.Proposals, 2)
				msg, ok := state.Proposals[0].Messages[0].GetCachedValue().(*govv1.MsgExecLegacyContent)
				require.True(t, ok)
				decoded, ok := msg.Content.GetCachedValue().(*legacyparams.ParameterChangeProposal)
				require.True(t, ok)
				return decoded
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, expected, tc.read(t))
		})
	}

	// Registering the type restores decoding only, not governance execution.
	require.False(t, chainApp.GovKeeper.LegacyRouter().HasRoute(legacyparams.RouterKey))
}

// The registry in MakeEncodingConfig is also the tx decoder's registry, so this
// pins the consensus-facing path: the same signed bytes fail to decode on v8.
func TestLegacyParamsProposalTxDecodes(t *testing.T) {
	chainApp := testutil.Setup(false, nil)
	txConfig := chainApp.EncodingConfig().TxConfig

	content := legacyparams.NewParameterChangeProposal(
		"title",
		"description",
		[]legacyparams.ParamChange{
			legacyparams.NewParamChange("staking", "MaxValidators", "100"),
		},
	)
	msg, err := govv1beta1.NewMsgSubmitProposal(content, sdk.NewCoins(), authtypes.NewModuleAddress(govtypes.ModuleName))
	require.NoError(t, err)

	builder := txConfig.NewTxBuilder()
	require.NoError(t, builder.SetMsgs(msg))
	txBytes, err := txConfig.TxEncoder()(builder.GetTx())
	require.NoError(t, err)

	decodedTx, err := txConfig.TxDecoder()(txBytes)
	require.NoError(t, err)
	require.Len(t, decodedTx.GetMsgs(), 1)
	decodedMsg, ok := decodedTx.GetMsgs()[0].(*govv1beta1.MsgSubmitProposal)
	require.True(t, ok)
	_, ok = decodedMsg.GetContent().(*legacyparams.ParameterChangeProposal)
	require.True(t, ok)
}

// A new parameter change proposal must stay rejected: the registration restores
// decoding of stored content, and must not revive the params governance route.
func TestLegacyParamsProposalSubmissionIsRejected(t *testing.T) {
	chainApp := testutil.Setup(false, nil)
	ctx := chainApp.NewContext(false)
	authority := authtypes.NewModuleAddress(govtypes.ModuleName)

	content := legacyparams.NewParameterChangeProposal(
		"title",
		"description",
		[]legacyparams.ParamChange{
			legacyparams.NewParamChange("staking", "MaxValidators", "100"),
		},
	)
	msg, err := govv1beta1.NewMsgSubmitProposal(content, sdk.NewCoins(), authority)
	require.NoError(t, err)

	msgServer := govkeeper.NewLegacyMsgServerImpl(authority.String(), govkeeper.NewMsgServerImpl(&chainApp.GovKeeper))
	_, err = msgServer.SubmitProposal(ctx, msg)

	require.ErrorIs(t, err, govtypes.ErrInvalidProposalType)
	require.Equal(t, uint32(6), govtypes.ErrInvalidProposalType.ABCICode())
}
