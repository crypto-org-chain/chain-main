package app

import (
	"github.com/crypto-org-chain/chain-main/v8/app/params"
	legacyparams "github.com/crypto-org-chain/chain-main/v8/x/legacy/params"

	"github.com/cosmos/cosmos-sdk/std"
)

// MakeEncodingConfig creates an EncodingConfig for testing
func MakeEncodingConfig() params.EncodingConfig {
	encodingConfig := params.MakeEncodingConfig()
	std.RegisterLegacyAminoCodec(encodingConfig.Amino)
	std.RegisterInterfaces(encodingConfig.InterfaceRegistry)
	legacyparams.RegisterInterfaces(encodingConfig.InterfaceRegistry)
	return encodingConfig
}
