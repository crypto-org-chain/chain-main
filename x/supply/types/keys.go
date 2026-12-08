package types

import (
	"cosmossdk.io/collections"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

const (
	// ModuleName defines the module name
	ModuleName = "supply"

	// StoreKey defines the primary module store key
	StoreKey = ModuleName

	// ReserveBurnAccount is the module account that escrows the Strategic Reserve until it is burned.
	ReserveBurnAccount = "reserve_burn"
)

var (
	// VestingAccountsKey is the legacy key of the vesting account list, deleted by the 1 -> 2 migration.
	VestingAccountsKey = []byte("vestingAccounts")

	// BurnConfigKey and the prefixes below do not overlap the legacy key, which starts with 0x76.
	BurnConfigKey = collections.NewPrefix(1)
	// NextBurnSeqKey stores the next schedule slot to burn.
	NextBurnSeqKey = collections.NewPrefix(2)
	// TotalBurnedKey stores the cumulative amount burned by the schedule.
	TotalBurnedKey = collections.NewPrefix(3)
	// BurnRecordsKey prefixes the burn records, keyed by seq.
	BurnRecordsKey = collections.NewPrefix(4)
)

// BurnAddress returns the all-zero address. Nobody can spend from it, so its balance is
// excluded from effective supply on every chain.
func BurnAddress() sdk.AccAddress {
	return make(sdk.AccAddress, 20)
}
