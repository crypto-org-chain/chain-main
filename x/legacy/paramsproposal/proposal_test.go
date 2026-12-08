package paramsproposal_test

import (
	"testing"

	"github.com/crypto-org-chain/chain-main/v8/x/legacy/paramsproposal"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
)

func TestParameterChangeProposal(t *testing.T) {
	pcp := paramsproposal.NewParameterChangeProposal("title", "description", []paramsproposal.ParamChange{
		paramsproposal.NewParamChange("staking", "MaxValidators", "150"),
	})

	require.Equal(t, "title", pcp.GetTitle())
	require.Equal(t, "description", pcp.GetDescription())
	require.Equal(t, paramsproposal.RouterKey, pcp.ProposalRoute())
	require.Equal(t, paramsproposal.ProposalTypeChange, pcp.ProposalType())
	require.True(t, govv1beta1.IsValidProposalType(pcp.ProposalType()))
}

func TestParameterChangeProposalValidateBasic(t *testing.T) {
	const title = "title"
	testCases := []struct {
		name    string
		title   string
		changes []paramsproposal.ParamChange
		wantErr error
	}{
		{
			name:    "valid",
			title:   title,
			changes: []paramsproposal.ParamChange{paramsproposal.NewParamChange("staking", "MaxValidators", "150")},
		},
		{
			name:    "blank title",
			changes: []paramsproposal.ParamChange{paramsproposal.NewParamChange("staking", "MaxValidators", "150")},
			wantErr: govtypes.ErrInvalidProposalContent,
		},
		{name: "no changes", title: title, wantErr: paramsproposal.ErrEmptyChanges},
		{
			name:    "empty subspace",
			title:   title,
			changes: []paramsproposal.ParamChange{paramsproposal.NewParamChange("", "MaxValidators", "150")},
			wantErr: paramsproposal.ErrEmptySubspace,
		},
		{
			name:    "empty key",
			title:   title,
			changes: []paramsproposal.ParamChange{paramsproposal.NewParamChange("staking", "", "150")},
			wantErr: paramsproposal.ErrEmptyKey,
		},
		{
			name:    "empty value",
			title:   title,
			changes: []paramsproposal.ParamChange{paramsproposal.NewParamChange("staking", "MaxValidators", "")},
			wantErr: paramsproposal.ErrEmptyValue,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := paramsproposal.NewParameterChangeProposal(tc.title, "description", tc.changes).ValidateBasic()
			if tc.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tc.wantErr)
		})
	}
}

func TestRegisterInterfaces(t *testing.T) {
	registry := codectypes.NewInterfaceRegistry()
	govv1beta1.RegisterInterfaces(registry)
	paramsproposal.RegisterInterfaces(registry)
	cdc := codec.NewProtoCodec(registry)

	content := paramsproposal.NewParameterChangeProposal("title", "description", []paramsproposal.ParamChange{
		paramsproposal.NewParamChange("staking", "MaxValidators", "150"),
	})
	packed, err := codectypes.NewAnyWithValue(content)
	require.NoError(t, err)
	require.Equal(t, "/cosmos.params.v1beta1.ParameterChangeProposal", packed.TypeUrl)

	bz, err := cdc.MarshalInterface(content)
	require.NoError(t, err)
	var decoded govv1beta1.Content
	require.NoError(t, cdc.UnmarshalInterface(bz, &decoded))
	require.Equal(t, content, decoded)
}

func TestRegisterLegacyAminoCodec(t *testing.T) {
	amino := codec.NewLegacyAmino()
	paramsproposal.RegisterLegacyAminoCodec(amino)

	content := paramsproposal.NewParameterChangeProposal("title", "description", []paramsproposal.ParamChange{
		paramsproposal.NewParamChange("staking", "MaxValidators", "150"),
	})
	bz, err := amino.MarshalJSON(content)
	require.NoError(t, err)
	require.Contains(t, string(bz), `"type":"cosmos-sdk/ParameterChangeProposal"`)

	var decoded paramsproposal.ParameterChangeProposal
	require.NoError(t, amino.UnmarshalJSON(bz, &decoded))
	require.Equal(t, *content, decoded)
}
