// Package params preserves decoding of historical x/params governance content.
//
// chain-main dropped the SDK x/params module in v7.0.0 (#1203), which removed
// the ParameterChangeProposal interface registration along with it. Proposals
// stored before that still carry the content, so since v7.0.0 governance
// queries and genesis export fail to decode them. SDK v0.55 no longer ships
// the module at all, so the type is frozen here.
//
// params.pb.go is the frozen SDK v0.53 generated code for
// cosmos/params/v1beta1/params.proto with only the Go package renamed. The
// proto package is unchanged, so the type URL
// /cosmos.params.v1beta1.ParameterChangeProposal matches the stored bytes.
package params

import (
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
)

// RegisterInterfaces registers the historical ParameterChangeProposal content type for decoding.
func RegisterInterfaces(registry codectypes.InterfaceRegistry) {
	registry.RegisterImplementations((*govv1beta1.Content)(nil), &ParameterChangeProposal{})
}
