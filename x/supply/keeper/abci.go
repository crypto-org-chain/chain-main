package keeper

import (
	"context"
	"fmt"

	"github.com/crypto-org-chain/chain-main/v8/x/supply/types"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// BeginBlocker runs every reserve burn that is due, then checks the supply cap. A failed
// burn is logged, reported with an event and retried in the next block. The cap check is
// the module's one intended halt: it panics when effective supply exceeds max supply.
func (k Keeper) BeginBlocker(ctx context.Context) error {
	cfg, found, err := k.GetBurnConfig(ctx)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	bondDenom, err := k.stakingKeeper.BondDenom(ctx)
	if err != nil {
		return err
	}

	sdkCtx := sdk.UnwrapSDKContext(ctx)
	if err := k.runDueBurns(sdkCtx, cfg, bondDenom); err != nil {
		return err
	}

	totalBurned, err := k.GetTotalBurned(ctx)
	if err != nil {
		return err
	}
	effective, _, _ := k.EffectiveSupply(ctx, bondDenom)
	maxSupply := cfg.MaxSupply(totalBurned)
	if effective.GT(maxSupply) {
		panic(fmt.Sprintf("effective supply exceeds maximum supply: %s > %s", effective, maxSupply))
	}
	return nil
}

func (k Keeper) runDueBurns(ctx sdk.Context, cfg types.BurnConfig, bondDenom string) error {
	blockTime := ctx.BlockTime().Unix()
	for {
		seq, err := k.NextBurnSeq.Get(ctx)
		if err != nil {
			return err
		}
		if seq > cfg.LastSeq || blockTime < cfg.DueTime(seq) {
			return nil
		}
		if err := k.burnSlot(ctx, cfg, seq, bondDenom); err != nil {
			k.logger(ctx).Error("reserve burn failed, retrying next block", "seq", seq, "error", err)
			return ctx.EventManager().EmitTypedEvent(&types.EventReserveBurnFailed{Seq: seq, Error: err.Error()})
		}
	}
}

// burnSlot burns one schedule slot in a cached context, so the bank burn and the burn
// accounting commit together or not at all.
func (k Keeper) burnSlot(ctx sdk.Context, cfg types.BurnConfig, seq uint32, bondDenom string) (err error) {
	cacheCtx, write := ctx.CacheContext()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()

	due := cfg.AmountPerBurn
	burn := math.MinInt(due, k.Escrow(cacheCtx, bondDenom))
	if burn.IsPositive() {
		if err := k.bankKeeper.BurnCoins(cacheCtx, types.ReserveBurnAccount, sdk.NewCoins(sdk.NewCoin(bondDenom, burn))); err != nil {
			return err
		}
	}

	totalBurned, err := k.GetTotalBurned(cacheCtx)
	if err != nil {
		return err
	}
	totalBurned = totalBurned.Add(burn)
	if err := k.TotalBurned.Set(cacheCtx, totalBurned); err != nil {
		return err
	}

	escrowAfter := k.Escrow(cacheCtx, bondDenom)
	maxSupplyAfter := cfg.MaxSupply(totalBurned)
	record := types.BurnRecord{
		Seq:            seq,
		ScheduledTime:  cfg.DueTime(seq),
		Height:         cacheCtx.BlockHeight(),
		BlockTime:      cacheCtx.BlockTime().Unix(),
		DueAmount:      due,
		BurnedAmount:   burn,
		MaxSupplyAfter: maxSupplyAfter,
		EscrowAfter:    escrowAfter,
	}
	if err := k.BurnRecords.Set(cacheCtx, seq, record); err != nil {
		return err
	}
	if err := k.NextBurnSeq.Set(cacheCtx, seq+1); err != nil {
		return err
	}

	em := cacheCtx.EventManager()
	if err := em.EmitTypedEvent(&types.EventReserveBurn{
		Seq:             seq,
		ScheduledTime:   record.ScheduledTime,
		Due:             due,
		Burned:          burn,
		TotalBurned:     totalBurned,
		EscrowAfter:     escrowAfter,
		MaxSupplyAfter:  maxSupplyAfter,
		BankSupplyAfter: k.bankKeeper.GetSupply(cacheCtx, bondDenom).Amount,
	}); err != nil {
		return err
	}
	if burn.LT(due) {
		k.logger(ctx).Error("reserve escrow short at due date", "seq", seq, "due", due, "burned", burn)
		if err := em.EmitTypedEvent(&types.EventReserveBurnShortfall{Seq: seq, Due: due, Burned: burn}); err != nil {
			return err
		}
	}

	write()
	k.logger(ctx).Info("reserve burn", "seq", seq, "burned", burn, "max_supply", maxSupplyAfter)
	return nil
}
