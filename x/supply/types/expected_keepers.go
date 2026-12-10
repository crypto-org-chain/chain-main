package types

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// BankKeeper defines the bank contract that must be fulfilled when
// creating a x/supply keeper.
type BankKeeper interface {
	GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin
	GetSupply(ctx context.Context, denom string) sdk.Coin
	IterateTotalSupply(ctx context.Context, cb func(sdk.Coin) bool)
	BurnCoins(ctx context.Context, moduleName string, amt sdk.Coins) error
}

// AccountKeeper defines the account contract that must be fulfilled when
// creating a x/supply keeper.
type AccountKeeper interface {
	GetModuleAddress(moduleName string) sdk.AccAddress
}

// StakingKeeper defines the staking contract that must be fulfilled when
// creating a x/supply keeper.
type StakingKeeper interface {
	BondDenom(ctx context.Context) (string, error)
}
