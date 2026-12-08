package app_test

import (
	"time"

	gogoproto "github.com/cosmos/gogoproto/proto"
	"github.com/crypto-org-chain/chain-main/v8/x/legacy/paramsproposal"

	"github.com/cosmos/cosmos-sdk/baseapp"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
)

const paramChangeTypeURL = "/cosmos.params.v1beta1.ParameterChangeProposal"

func legacyParamChange() *paramsproposal.ParameterChangeProposal {
	return paramsproposal.NewParameterChangeProposal(
		"Increase max validators",
		"Raise staking MaxValidators",
		[]paramsproposal.ParamChange{paramsproposal.NewParamChange("staking", "MaxValidators", "150")},
	)
}

func (suite *AppTestSuite) govAuthority() string {
	return authtypes.NewModuleAddress(govtypes.ModuleName).String()
}

func (suite *AppTestSuite) legacyParamChangeProposal(id uint64) govv1.Proposal {
	suite.T().Helper()
	msg, err := govv1.NewLegacyContent(legacyParamChange(), suite.govAuthority())
	suite.Require().NoError(err)
	submitTime := time.Date(2021, 6, 1, 0, 0, 0, 0, time.UTC)
	proposal, err := govv1.NewProposal(
		[]sdk.Msg{msg}, id, submitTime, submitTime.Add(time.Hour), "",
		"Increase max validators", "Raise staking MaxValidators",
		sdk.AccAddress("proposer____________"), false,
	)
	suite.Require().NoError(err)
	proposal.Status = govv1.StatusPassed
	return proposal
}

func (suite *AppTestSuite) requireParamChangeContent(msgs []*codectypes.Any) {
	suite.T().Helper()
	suite.Require().Len(msgs, 1)
	suite.Require().Equal(sdk.MsgTypeURL(&govv1.MsgExecLegacyContent{}), msgs[0].TypeUrl)
	execMsg, ok := msgs[0].GetCachedValue().(*govv1.MsgExecLegacyContent)
	suite.Require().True(ok, "messages[0] not unpacked: %T", msgs[0].GetCachedValue())
	content, err := govv1.LegacyContentFromMessage(execMsg)
	suite.Require().NoError(err)
	suite.Require().Equal(legacyParamChange(), content)
}

func (suite *AppTestSuite) TestLegacyParamChangeProposalRegistered() {
	registry := suite.app.InterfaceRegistry()

	resolved, err := registry.Resolve(paramChangeTypeURL)
	suite.Require().NoError(err)
	suite.Require().IsType(&paramsproposal.ParameterChangeProposal{}, resolved)

	var content govv1beta1.Content
	packed, err := codectypes.NewAnyWithValue(legacyParamChange())
	suite.Require().NoError(err)
	suite.Require().NoError(registry.UnpackAny(packed, &content))
	suite.Require().Equal(legacyParamChange(), content)

	aminoJSON, err := suite.app.LegacyAmino().MarshalJSON(legacyParamChange())
	suite.Require().NoError(err)
	suite.Require().Contains(string(aminoJSON), `"type":"cosmos-sdk/ParameterChangeProposal"`)
}

func (suite *AppTestSuite) TestLegacyParamChangeProposalCodecRoundTrip() {
	cdc := suite.app.AppCodec()
	proposal := suite.legacyParamChangeProposal(2)

	testCases := []struct {
		name      string
		marshal   func(gogoproto.Message) ([]byte, error)
		unmarshal func([]byte, gogoproto.Message) error
	}{
		{"binary", cdc.Marshal, cdc.Unmarshal},
		{"json", cdc.MarshalJSON, cdc.UnmarshalJSON},
	}

	for _, tc := range testCases {
		suite.Run(tc.name, func() {
			bz, err := tc.marshal(&proposal)
			suite.Require().NoError(err)

			var decoded govv1.Proposal
			suite.Require().NoError(tc.unmarshal(bz, &decoded))
			suite.requireParamChangeContent(decoded.Messages)
		})
	}
}

func (suite *AppTestSuite) TestLegacyParamChangeProposalQuery() {
	proposal := suite.legacyParamChangeProposal(2)
	suite.Require().NoError(suite.app.GovKeeper.SetProposal(suite.ctx, proposal))

	helper := &baseapp.QueryServiceTestHelper{GRPCQueryRouter: suite.app.GRPCQueryRouter(), Ctx: suite.ctx}

	resp, err := govv1.NewQueryClient(helper).Proposals(suite.ctx, &govv1.QueryProposalsRequest{})
	suite.Require().NoError(err)
	suite.Require().Len(resp.Proposals, 1)
	suite.Require().Equal(proposal.Id, resp.Proposals[0].Id)
	suite.Require().NoError(resp.Proposals[0].UnpackInterfaces(suite.app.InterfaceRegistry()))
	suite.requireParamChangeContent(resp.Proposals[0].Messages)

	bz, err := suite.app.AppCodec().MarshalJSON(resp)
	suite.Require().NoError(err)
	suite.Require().Contains(string(bz), paramChangeTypeURL)
}

func (suite *AppTestSuite) TestLegacyParamChangeProposalSubmitRejected() {
	proposer := sdk.AccAddress("proposer____________").String()
	v1Server := govkeeper.NewMsgServerImpl(&suite.app.GovKeeper)

	testCases := []struct {
		name   string
		submit func() error
	}{
		{
			name: "v1 MsgExecLegacyContent",
			submit: func() error {
				msg, err := govv1.NewLegacyContent(legacyParamChange(), suite.govAuthority())
				suite.Require().NoError(err)
				submit, err := govv1.NewMsgSubmitProposal([]sdk.Msg{msg}, nil, proposer, "", "title", "summary", false)
				suite.Require().NoError(err)
				_, err = v1Server.SubmitProposal(suite.ctx, submit)
				return err
			},
		},
		{
			name: "v1beta1 content",
			submit: func() error {
				submit, err := govv1beta1.NewMsgSubmitProposal(legacyParamChange(), nil, sdk.MustAccAddressFromBech32(proposer))
				suite.Require().NoError(err)
				_, err = govkeeper.NewLegacyMsgServerImpl(suite.govAuthority(), v1Server).SubmitProposal(suite.ctx, submit)
				return err
			},
		},
	}

	for _, tc := range testCases {
		suite.Run(tc.name, func() {
			suite.Require().ErrorIs(tc.submit(), govtypes.ErrNoProposalHandlerExists)
		})
	}
}
