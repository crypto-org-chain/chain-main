package app_test

import (
	"math"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/crypto-org-chain/chain-main/v8/testutil"
	"github.com/stretchr/testify/suite"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
)

type BlockGasMeterTestSuite struct {
	suite.Suite
}

func TestBlockGasMeterTestSuite(t *testing.T) {
	suite.Run(t, new(BlockGasMeterTestSuite))
}

func (s *BlockGasMeterTestSuite) TestFinalizeBlockMetersMaxGas() {
	testCases := []struct {
		name     string
		maxGas   int64
		expLimit storetypes.Gas
	}{
		{name: "positive max_gas caps block gas", maxGas: 1_000_000, expLimit: 1_000_000},
		{name: "max_gas -1 leaves block gas unbounded", maxGas: -1, expLimit: math.MaxUint64},
	}
	for _, tc := range testCases {
		s.Run(tc.name, func() {
			chainApp := testutil.Setup(false, nil)
			_, err := chainApp.Commit()
			s.Require().NoError(err)

			// Params written to the previous block's state after its FinalizeBlock would be lost, so write into the next block's.
			ctx := chainApp.NewNextBlockContext(cmtproto.Header{Height: chainApp.LastBlockHeight() + 1})
			params := chainApp.GetConsensusParams(ctx)
			params.Block.MaxGas = tc.maxGas
			s.Require().NoError(chainApp.StoreConsensusParams(ctx, params))
			_, err = chainApp.FinalizeBlock(&abci.RequestFinalizeBlock{
				Height: chainApp.LastBlockHeight() + 1,
				Hash:   chainApp.LastCommitID().Hash,
			})
			s.Require().NoError(err)

			// A disabled meter reports a limit of 0 whatever max_gas is.
			s.Require().Equal(tc.expLimit, chainApp.GetContextForFinalizeBlock(nil).BlockGasMeter().Limit())
		})
	}
}
