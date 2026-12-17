package app

import (
	"fmt"

	supplytypes "github.com/crypto-org-chain/chain-main/v8/x/supply/types"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/bech32"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
)

const croeseidChainID = "testnet-croeseid-4"

// ReserveBurnSpec is the per-chain Strategic Reserve burn schedule of the v9 upgrade (ADR 008).
type ReserveBurnSpec struct {
	// ReserveAddress is bech32 with the chain's own prefix; only its bytes are used.
	ReserveAddress string
	TotalToBurn    math.Int
	AmountPerBurn  math.Int
	FirstSeq       uint32
	LastSeq        uint32
	// ScheduleStart of 0 means one period before the upgrade block, so burn #FirstSeq=1 runs in that block.
	ScheduleStart int64
	PeriodSeconds int64
}

// ReserveBurnSpecs returns the burn schedules by chain-id; chain-ids and reserve addresses
// are those of the v5 reserve vesting. Any other chain gets no burn state and no cap.
func ReserveBurnSpecs() map[string]ReserveBurnSpec {
	total := math.NewIntWithDecimal(5, 18)
	perBurn := math.NewIntWithDecimal(125, 15)
	return map[string]ReserveBurnSpec{
		"crypto-org-chain-mainnet-1": {
			ReserveAddress: "cro198pra975lcj526974r80fflr6retphnl3l7f4h",
			TotalToBurn:    total,
			AmountPerBurn:  perBurn,
			FirstSeq:       21,
			LastSeq:        60,
			ScheduleStart:  1742267037,
			PeriodSeconds:  2628000,
		},
		croeseidChainID: {
			ReserveAddress: "tcro1t7y7hzl3spx8pdqfzsmw5u5n3y2fwg2nh9rngm",
			TotalToBurn:    total,
			AmountPerBurn:  perBurn,
			FirstSeq:       1,
			LastSeq:        40,
			PeriodSeconds:  3600,
		},
		"chaintest": {
			ReserveAddress: "cro1jgt29q28ehyc6p0fd5wqhwswfxv59lhppz3v65",
			TotalToBurn:    math.NewInt(400_000_000_000),
			AmountPerBurn:  math.NewInt(10_000_000_000),
			FirstSeq:       1,
			LastSeq:        40,
			PeriodSeconds:  2,
		},
	}
}

// seedReserveBurn sweeps the reserve's locked coins into the reserve_burn escrow and writes
// the burn configuration with the supply cap anchor. Except on Croeseid, it only takes coins the
// owner cannot spend; anything else missing from the escrow shows as funding_shortfall.
func (app *ChainApp) seedReserveBurn(ctx sdk.Context, bondDenom string) error {
	logger := ctx.Logger()
	spec, ok := ReserveBurnSpecs()[ctx.ChainID()]
	if !ok {
		logger.Info("v9: no reserve burn configuration for this chain", "chain_id", ctx.ChainID())
		return nil
	}
	_, bz, err := bech32.DecodeAndConvert(spec.ReserveAddress)
	if err != nil {
		return fmt.Errorf("reserve address %s: %w", spec.ReserveAddress, err)
	}
	reserveAddr := sdk.AccAddress(bz)
	escrowAddr := authtypes.NewModuleAddress(supplytypes.ReserveBurnAccount)

	prefunded := app.BankKeeper.GetBalance(ctx, escrowAddr, bondDenom).Amount
	reserveBefore := app.BankKeeper.GetBalance(ctx, reserveAddr, bondDenom).Amount
	logger.Info("v9: reserve before sweep", "reserve", reserveAddr.String(), "balance", reserveBefore, "prefunded", prefunded)

	acc := app.AccountKeeper.GetAccount(ctx, reserveAddr)
	accountType := fmt.Sprintf("%T", acc)
	locked, swept := math.ZeroInt(), math.ZeroInt()

	pva, isPeriodic := acc.(*vestingtypes.PeriodicVestingAccount)
	if isPeriodic {
		locked = pva.LockedCoins(ctx.BlockTime()).AmountOf(bondDenom)

		// Bank refuses to move locked vesting coins, so the account becomes a plain one first.
		base := authtypes.NewBaseAccount(reserveAddr, pva.GetPubKey(), pva.GetAccountNumber(), pva.GetSequence())
		app.AccountKeeper.SetAccount(ctx, base)

		swept = math.MinInt(locked, reserveBefore)
		if swept.LT(locked) {
			logger.Error("v9: reserve balance below its locked amount", "locked", locked, "balance", reserveBefore)
		}
		if swept.IsPositive() {
			coins := sdk.NewCoins(sdk.NewCoin(bondDenom, swept))
			if err := app.BankKeeper.SendCoinsFromAccountToModule(ctx, reserveAddr, supplytypes.ReserveBurnAccount, coins); err != nil {
				return fmt.Errorf("sweep reserve: %w", err)
			}
		}
	} else {
		logger.Error("v9: reserve is not a periodic vesting account, nothing swept", "account_type", accountType)
	}

	if ctx.ChainID() == croeseidChainID {
		missing := spec.TotalToBurn.Sub(prefunded).Sub(swept)
		swept = swept.Add(app.sweepCroeseidReserve(ctx, reserveAddr, missing, bondDenom))
	}

	effective, _, _ := app.SupplyKeeper.EffectiveSupply(ctx, bondDenom)
	scheduleStart := spec.ScheduleStart
	if scheduleStart == 0 {
		scheduleStart = ctx.BlockTime().Unix() - spec.PeriodSeconds
	}
	cfg := supplytypes.BurnConfig{
		TotalToBurn:     spec.TotalToBurn,
		AmountPerBurn:   spec.AmountPerBurn,
		FirstSeq:        spec.FirstSeq,
		LastSeq:         spec.LastSeq,
		ScheduleStart:   scheduleStart,
		PeriodSeconds:   spec.PeriodSeconds,
		ReserveAddress:  reserveAddr.String(),
		MaxSupplyAnchor: effective,
		Prefunded:       prefunded,
		Swept:           swept,
	}
	if err := app.SupplyKeeper.SetBurnState(ctx, cfg); err != nil {
		return err
	}

	em := ctx.EventManager()
	if err := em.EmitTypedEvent(&supplytypes.EventReserveEscrowed{
		ReserveAddress:     reserveAddr.String(),
		ReserveAccountType: accountType,
		Prefunded:          prefunded,
		Swept:              swept,
		LockedAtUpgrade:    locked,
		TotalEscrowed:      cfg.TotalEscrowed(),
		FundingShortfall:   cfg.FundingShortfall(),
	}); err != nil {
		return err
	}
	if err := em.EmitTypedEvent(&supplytypes.EventMaxSupplySet{Anchor: effective}); err != nil {
		return err
	}

	logger.Info("v9: reserve burn configured",
		"reserve_balance_after", app.BankKeeper.GetBalance(ctx, reserveAddr, bondDenom).Amount,
		"swept", swept, "total_escrowed", cfg.TotalEscrowed(), "funding_shortfall", cfg.FundingShortfall(),
		"max_supply_anchor", effective, "first_due", cfg.DueTime(cfg.FirstSeq))
	return nil
}

// sweepCroeseidReserve moves up to missing spendable coins from the Croeseid reserve to the escrow
// and returns the amount moved: the coins are all vested, and no known key holder can send them
// before the upgrade as on mainnet. It never fails the upgrade: the rest shows as funding_shortfall.
func (app *ChainApp) sweepCroeseidReserve(ctx sdk.Context, reserve sdk.AccAddress, missing math.Int, bondDenom string) math.Int {
	logger := ctx.Logger()
	amount := math.MinInt(missing, app.BankKeeper.SpendableCoins(ctx, reserve).AmountOf(bondDenom))
	if amount.LT(missing) {
		logger.Error("v9: reserve cannot cover the escrow", "reserve", reserve.String(), "missing", missing, "spendable", amount)
	}
	if !amount.IsPositive() {
		return math.ZeroInt()
	}
	cacheCtx, write := ctx.CacheContext()
	coins := sdk.NewCoins(sdk.NewCoin(bondDenom, amount))
	if err := app.BankKeeper.SendCoinsFromAccountToModule(cacheCtx, reserve, supplytypes.ReserveBurnAccount, coins); err != nil {
		logger.Error("v9: sweeping the spendable reserve failed", "reserve", reserve.String(), "amount", amount, "error", err)
		return math.ZeroInt()
	}
	write()
	logger.Info("v9: swept the spendable reserve", "reserve", reserve.String(), "amount", amount)
	return amount
}

// removeMintModuleAccount deletes the x/mint module account when it is empty, so no
// account holding the Minter permission is left in state.
func (app *ChainApp) removeMintModuleAccount(ctx sdk.Context) {
	addr := authtypes.NewModuleAddress(legacyMintModuleName)
	acc := app.AccountKeeper.GetAccount(ctx, addr)
	if acc == nil {
		return
	}
	if balance := app.BankKeeper.GetAllBalances(ctx, addr); !balance.IsZero() {
		ctx.Logger().Error("v9: mint module account is not empty, leaving it", "balance", balance.String())
		return
	}
	app.AccountKeeper.RemoveAccount(ctx, acc)
	ctx.Logger().Info("v9: removed the mint module account", "address", addr.String())
}
