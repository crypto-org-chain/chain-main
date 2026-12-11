package params

import (
	errorsmod "cosmossdk.io/errors"

	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
)

// Legacy x/params content validation errors, kept at their original codes.
var (
	errEmptyChanges  = errorsmod.Register(ModuleName, 4, "submitted parameter changes are empty")
	errEmptySubspace = errorsmod.Register(ModuleName, 5, "parameter subspace is empty")
	errEmptyKey      = errorsmod.Register(ModuleName, 6, "parameter key is empty")
	errEmptyValue    = errorsmod.Register(ModuleName, 7, "parameter value is empty")
)

var _ govv1beta1.Content = (*ParameterChangeProposal)(nil)

// NewParameterChangeProposal returns a ParameterChangeProposal.
func NewParameterChangeProposal(title, description string, changes []ParamChange) *ParameterChangeProposal {
	return &ParameterChangeProposal{Title: title, Description: description, Changes: changes}
}

// NewParamChange returns a ParamChange.
func NewParamChange(subspace, key, value string) ParamChange {
	return ParamChange{Subspace: subspace, Key: key, Value: value}
}

// GetTitle returns the proposal title.
func (pcp *ParameterChangeProposal) GetTitle() string { return pcp.Title }

// GetDescription returns the proposal description.
func (pcp *ParameterChangeProposal) GetDescription() string { return pcp.Description }

// ProposalRoute returns the legacy x/params routing key.
func (pcp *ParameterChangeProposal) ProposalRoute() string { return RouterKey }

// ProposalType returns the legacy proposal type.
func (pcp *ParameterChangeProposal) ProposalType() string { return ProposalTypeChange }

// ValidateBasic validates the proposal title, description, and changes.
func (pcp *ParameterChangeProposal) ValidateBasic() error {
	if err := govv1beta1.ValidateAbstract(pcp); err != nil {
		return err
	}
	if len(pcp.Changes) == 0 {
		return errEmptyChanges
	}
	for _, pc := range pcp.Changes {
		if len(pc.Subspace) == 0 {
			return errEmptySubspace
		}
		if len(pc.Key) == 0 {
			return errEmptyKey
		}
		if len(pc.Value) == 0 {
			return errEmptyValue
		}
	}
	return nil
}
