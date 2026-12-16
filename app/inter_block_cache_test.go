package app_test

import (
	"bytes"
	"sync"
	"testing"

	dbm "github.com/cosmos/cosmos-db"
	"github.com/crypto-org-chain/chain-main/v8/app"
	"github.com/crypto-org-chain/chain-main/v8/testutil"
	memiavlstore "github.com/crypto-org-chain/cronos-store/store"
	"github.com/stretchr/testify/suite"

	"cosmossdk.io/log/v2"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/server"
	"github.com/cosmos/cosmos-sdk/store/v2/cache"
	pruningtypes "github.com/cosmos/cosmos-sdk/store/v2/pruning/types"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type InterBlockCacheTestSuite struct {
	suite.Suite
}

func TestInterBlockCacheTestSuite(t *testing.T) {
	suite.Run(t, new(InterBlockCacheTestSuite))
}

func (s *InterBlockCacheTestSuite) TestInterBlockCacheIgnored() {
	testCases := []struct {
		name     string
		malleate func(opts simtestutil.AppOptionsMap)
	}{
		{
			name:     "iavl with the flag on",
			malleate: func(simtestutil.AppOptionsMap) {},
		},
		{
			name: "iavl with the flag off",
			malleate: func(opts simtestutil.AppOptionsMap) {
				opts[server.FlagInterBlockCache] = false
			},
		},
		{
			name: "memiavl",
			malleate: func(opts simtestutil.AppOptionsMap) {
				opts[memiavlstore.FlagMemIAVL] = true
			},
		},
	}
	for _, tc := range testCases {
		s.Run(tc.name, func() {
			opts := simtestutil.AppOptionsMap{
				flags.FlagHome:             s.T().TempDir(),
				flags.FlagChainID:          testutil.ChainID,
				server.FlagPruning:         pruningtypes.PruningOptionDefault,
				server.FlagInterBlockCache: true,
			}
			tc.malleate(opts)

			logs := &lockedBuffer{}
			baseAppOptions := append(server.DefaultBaseappOptions(opts), baseapp.SetChainID(testutil.ChainID))
			chainApp := app.New(log.NewLogger(logs), dbm.NewMemDB(), true, opts, baseAppOptions...)
			s.T().Cleanup(func() { s.Require().NoError(chainApp.Close()) })

			keys, _, _ := app.StoreKeys()
			for name := range keys {
				_, wrapped := chainApp.CommitMultiStore().GetKVStore(chainApp.GetKey(name)).(*cache.CommitKVStoreCache)
				s.Require().False(wrapped, "store %s is wrapped by the inter-block cache", name)
			}
			// export prints its JSON to the same stdout the logger writes to.
			s.Require().NotContains(logs.String(), server.FlagInterBlockCache)
		})
	}
}
