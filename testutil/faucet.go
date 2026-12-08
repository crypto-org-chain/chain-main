package testutil

import (
	"context"

	ibctransfertypes "github.com/lfdt-ibc/ibc-go/v11/modules/apps/transfer/types"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

const (
	faucetName = "test-faucet"
	// voucherMinter mints test coins of other denoms. It must not be the mint module, which
	// is going away, and nothing may mint the bond denom.
	voucherMinter = ibctransfertypes.ModuleName
)

// FaucetGenesisAmount returns the bond-denom (sdk.DefaultBondDenom) balance the faucet
// gets at genesis.
func FaucetGenesisAmount() sdkmath.Int {
	return sdkmath.NewIntWithDecimal(1, 18)
}

// BankKeeper is the subset of the bank keeper the faucet needs.
type BankKeeper interface {
	MintCoins(ctx context.Context, moduleName string, amt sdk.Coins) error
	SendCoins(ctx context.Context, fromAddr, toAddr sdk.AccAddress, amt sdk.Coins) error
	SendCoinsFromAccountToModule(ctx context.Context, senderAddr sdk.AccAddress, recipientModule string, amt sdk.Coins) error
	SendCoinsFromModuleToAccount(ctx context.Context, senderModule string, recipientAddr sdk.AccAddress, amt sdk.Coins) error
	SendCoinsFromModuleToModule(ctx context.Context, senderModule, recipientModule string, amt sdk.Coins) error
}

// FaucetAddress returns the genesis account test funding is paid from. It is derived
// from a hash, so no key exists for it.
func FaucetAddress() sdk.AccAddress {
	return authtypes.NewModuleAddress(faucetName)
}

// FundAccount sends amounts to addr. Bond-denom coins come from the faucet's genesis
// balance, so bank supply does not change; coins of other denoms are minted by the
// IBC transfer module account.
func FundAccount(ctx context.Context, bk BankKeeper, addr sdk.AccAddress, amounts sdk.Coins) error {
	fromFaucet, toMint := splitFaucetCoins(amounts)
	if !toMint.Empty() {
		if err := bk.MintCoins(ctx, voucherMinter, toMint); err != nil {
			return err
		}
		if err := bk.SendCoinsFromModuleToAccount(ctx, voucherMinter, addr, toMint); err != nil {
			return err
		}
	}
	if fromFaucet.Empty() {
		return nil
	}
	return bk.SendCoins(ctx, FaucetAddress(), addr, fromFaucet)
}

// FundModuleAccount is FundAccount for a module account.
func FundModuleAccount(ctx context.Context, bk BankKeeper, recipientMod string, amounts sdk.Coins) error {
	fromFaucet, toMint := splitFaucetCoins(amounts)
	if !toMint.Empty() {
		if err := bk.MintCoins(ctx, voucherMinter, toMint); err != nil {
			return err
		}
		if err := bk.SendCoinsFromModuleToModule(ctx, voucherMinter, recipientMod, toMint); err != nil {
			return err
		}
	}
	if fromFaucet.Empty() {
		return nil
	}
	return bk.SendCoinsFromAccountToModule(ctx, FaucetAddress(), recipientMod, fromFaucet)
}

func splitFaucetCoins(amounts sdk.Coins) (fromFaucet, toMint sdk.Coins) {
	for _, c := range amounts {
		if c.Denom == sdk.DefaultBondDenom {
			fromFaucet = fromFaucet.Add(c)
			continue
		}
		toMint = toMint.Add(c)
	}
	return fromFaucet, toMint
}
