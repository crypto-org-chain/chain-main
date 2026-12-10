package keeper

import (
	"context"
	"errors"
	"fmt"

	"github.com/crypto-org-chain/chain-main/v8/x/supply/types"

	"cosmossdk.io/collections"
	corestore "cosmossdk.io/core/store"
	"cosmossdk.io/log/v2"
	"cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Keeper for supply module
type Keeper struct {
	cdc           codec.BinaryCodec
	storeService  corestore.KVStoreService
	bankKeeper    types.BankKeeper
	accountKeeper types.AccountKeeper
	stakingKeeper types.StakingKeeper

	Schema      collections.Schema
	BurnConfig  collections.Item[types.BurnConfig]
	NextBurnSeq collections.Item[uint32]
	TotalBurned collections.Item[math.Int]
	BurnRecords collections.Map[uint32, types.BurnRecord]
}

// NewKeeper returns a new keeper
func NewKeeper(
	cdc codec.BinaryCodec,
	storeService corestore.KVStoreService,
	bankKeeper types.BankKeeper,
	accountKeeper types.AccountKeeper,
	stakingKeeper types.StakingKeeper,
) Keeper {
	sb := collections.NewSchemaBuilder(storeService)
	k := Keeper{
		cdc:           cdc,
		storeService:  storeService,
		bankKeeper:    bankKeeper,
		accountKeeper: accountKeeper,
		stakingKeeper: stakingKeeper,
		BurnConfig:    collections.NewItem(sb, types.BurnConfigKey, "burn_config", codec.CollValue[types.BurnConfig](cdc)),
		NextBurnSeq:   collections.NewItem(sb, types.NextBurnSeqKey, "next_burn_seq", collections.Uint32Value),
		TotalBurned:   collections.NewItem(sb, types.TotalBurnedKey, "total_burned", sdk.IntValue),
		BurnRecords:   collections.NewMap(sb, types.BurnRecordsKey, "burn_records", collections.Uint32Key, codec.CollValue[types.BurnRecord](cdc)),
	}
	schema, err := sb.Build()
	if err != nil {
		panic(err)
	}
	k.Schema = schema
	return k
}

func (k Keeper) logger(ctx context.Context) log.Logger {
	return sdk.UnwrapSDKContext(ctx).Logger().With("module", "x/"+types.ModuleName)
}

// GetTotalSupply returns the current total supply in the system
func (k Keeper) GetTotalSupply(ctx context.Context) sdk.Coins {
	var totalSupply sdk.Coins
	k.bankKeeper.IterateTotalSupply(ctx, func(coin sdk.Coin) bool {
		totalSupply = totalSupply.Add(coin)
		return false
	})
	return totalSupply
}

// GetBurnConfig returns the burn configuration and whether one is set.
func (k Keeper) GetBurnConfig(ctx context.Context) (types.BurnConfig, bool, error) {
	cfg, err := k.BurnConfig.Get(ctx)
	if errors.Is(err, collections.ErrNotFound) {
		return types.BurnConfig{}, false, nil
	}
	if err != nil {
		return types.BurnConfig{}, false, err
	}
	return cfg, true, nil
}

// GetTotalBurned returns the cumulative amount burned by the schedule.
func (k Keeper) GetTotalBurned(ctx context.Context) (math.Int, error) {
	total, err := k.TotalBurned.Get(ctx)
	if errors.Is(err, collections.ErrNotFound) {
		return math.ZeroInt(), nil
	}
	return total, err
}

// ReserveBurnAddress returns the address of the reserve_burn escrow module account.
func (k Keeper) ReserveBurnAddress() sdk.AccAddress {
	return k.accountKeeper.GetModuleAddress(types.ReserveBurnAccount)
}

// Escrow returns the bond-denom balance of the reserve_burn account.
func (k Keeper) Escrow(ctx context.Context, bondDenom string) math.Int {
	return k.bankKeeper.GetBalance(ctx, k.ReserveBurnAddress(), bondDenom).Amount
}

// EffectiveSupply returns the bond-denom bank supply minus the burn-address balance,
// together with both components.
func (k Keeper) EffectiveSupply(ctx context.Context, bondDenom string) (effective, bankSupply, burnAddrBalance math.Int) {
	bankSupply = k.bankKeeper.GetSupply(ctx, bondDenom).Amount
	burnAddrBalance = k.bankKeeper.GetBalance(ctx, types.BurnAddress(), bondDenom).Amount
	return bankSupply.Sub(burnAddrBalance), bankSupply, burnAddrBalance
}

// SetBurnState writes the burn configuration and resets progress to the first slot.
// It is meant for the upgrade handler; the configuration must be complete.
func (k Keeper) SetBurnState(ctx context.Context, cfg types.BurnConfig) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid burn config: %w", err)
	}
	if err := k.BurnConfig.Set(ctx, cfg); err != nil {
		return err
	}
	if err := k.NextBurnSeq.Set(ctx, cfg.FirstSeq); err != nil {
		return err
	}
	return k.TotalBurned.Set(ctx, math.ZeroInt())
}

func sdkBlockTime(ctx context.Context) int64 {
	return sdk.UnwrapSDKContext(ctx).BlockTime().Unix()
}
