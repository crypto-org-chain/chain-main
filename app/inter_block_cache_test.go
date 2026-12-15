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

const interBlockCacheWarning = "inter-block-cache is ignored"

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
		expWarn  bool
	}{
		{
			name:     "iavl with the flag on warns",
			malleate: func(simtestutil.AppOptionsMap) {},
			expWarn:  true,
		},
		{
			name: "iavl with the flag off is silent",
			malleate: func(opts simtestutil.AppOptionsMap) {
				opts[server.FlagInterBlockCache] = false
			},
		},
		{
			name: "memiavl never used the cache, so it is silent",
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
			if tc.expWarn {
				s.Require().Contains(logs.String(), interBlockCacheWarning)
			} else {
				s.Require().NotContains(logs.String(), interBlockCacheWarning)
			}
		})
	}
}
