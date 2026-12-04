// Package params preserves decoding of historical x/params governance content.
//
// Cosmos SDK v0.55 removed x/params, including the ParameterChangeProposal
// interface registration. Proposals submitted before the removal still store
// that content, so without the registration governance queries and genesis
// export fail to decode them.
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
