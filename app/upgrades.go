package app

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"cosmossdk.io/math"
	upgradetypes "cosmossdk.io/x/upgrade/types"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	distrkeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
)

const UpgradeV9PlanName = "v9"

func EnsureModuleAccountIfExists(ctx sdk.Context, ak authkeeper.AccountKeeper, moduleName string, perms ...string) error {
	addr := ak.GetModuleAddress(moduleName)
	if addr == nil {
		return fmt.Errorf("module %q is not registered in maccPerms", moduleName)
	}
	acc := ak.GetAccount(ctx, addr)
	// creation of module account should be handled by the module itself
	if acc == nil {
		return nil
	}
	if _, ok := acc.(sdk.ModuleAccountI); ok {
		return nil
	}
	baseAcc, ok := acc.(*authtypes.BaseAccount)
	if !ok {
		return fmt.Errorf("account at %s for module %q is %T, cannot convert to module account", addr, moduleName, acc)
	}
	macc := authtypes.NewModuleAccount(baseAcc, moduleName, perms...)
	if err := macc.Validate(); err != nil {
		return fmt.Errorf("module account %q: %w", moduleName, err)
	}
	ak.SetModuleAccount(ctx, macc)
	ctx.Logger().Info("converted base account to module account", "module", moduleName, "address", addr.String())
	return nil
}

func (app *ChainApp) RegisterUpgradeHandlers(cdc codec.BinaryCodec) {
	app.registerV9UpgradeHandler()
}

// The v9 binary must replace v8 at one height: its CometBFT accepts ML-DSA-65 keys and larger
// commit signatures that v8 rejects, so mixed binaries diverge on the same block.
func (app *ChainApp) registerV9UpgradeHandler() {
	app.UpgradeKeeper.SetUpgradeHandler(UpgradeV9PlanName, func(ctx context.Context, plan upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
		sdkCtx := sdk.UnwrapSDKContext(ctx)

		sdkCtx.Logger().Info("v9: running module migrations...")
		m, err := app.ModuleManager.RunMigrations(ctx, app.configurator, fromVM)
		if err != nil {
			return map[string]uint64{}, err
		}

		if err := app.CircuitKeeper.DisableList.Set(ctx, sdk.MsgTypeURL(&distrtypes.MsgDepositValidatorRewardsPool{})); err != nil {
			return map[string]uint64{}, err
		}

		bondDenom, err := app.StakingKeeper.BondDenom(ctx)
		if err != nil {
			return map[string]uint64{}, err
		}
		if err := RemoveNonBondDenomsFromDistribution(ctx, app.DistrKeeper, app.BankKeeper, app.AccountKeeper, bondDenom); err != nil {
			return map[string]uint64{}, err
		}

		sdkCtx.Logger().Info("v9: upgrade completed", "plan", plan.Name, "version_map", m)
		return m, nil
	})
}

func RemoveNonBondDenomsFromDistribution(ctx context.Context, dk distrkeeper.Keeper, bk bankkeeper.Keeper, ak authkeeper.AccountKeeper, bondDenom string) error {
	type historicalRewards struct {
		val     sdk.ValAddress
		period  uint64
		rewards distrtypes.ValidatorHistoricalRewards
	}
	var historicals []historicalRewards
	dk.IterateValidatorHistoricalRewards(ctx, func(val sdk.ValAddress, period uint64, rewards distrtypes.ValidatorHistoricalRewards) bool {
		if ratio, changed := bondDenomOnly(rewards.CumulativeRewardRatio, bondDenom); changed {
			rewards.CumulativeRewardRatio = ratio
			historicals = append(historicals, historicalRewards{bytes.Clone(val), period, rewards})
		}
		return false
	})
	for _, h := range historicals {
		if err := dk.SetValidatorHistoricalRewards(ctx, h.val, h.period, h.rewards); err != nil {
			return err
		}
	}

	var vals []sdk.ValAddress
	dk.IterateValidatorOutstandingRewards(ctx, func(val sdk.ValAddress, _ distrtypes.ValidatorOutstandingRewards) bool {
		vals = append(vals, bytes.Clone(val))
		return false
	})
	for _, val := range vals {
		current, err := dk.GetValidatorCurrentRewards(ctx, val)
		if err != nil {
			return err
		}
		if rewards, changed := bondDenomOnly(current.Rewards, bondDenom); changed {
			current.Rewards = rewards
			if err := dk.SetValidatorCurrentRewards(ctx, val, current); err != nil {
				return err
			}
		}

		commission, err := dk.GetValidatorAccumulatedCommission(ctx, val)
		if err != nil {
			return err
		}
		if coins, changed := bondDenomOnly(commission.Commission, bondDenom); changed {
			commission.Commission = coins
			if err := dk.SetValidatorAccumulatedCommission(ctx, val, commission); err != nil {
				return err
			}
		}

		outstanding, err := dk.GetValidatorOutstandingRewards(ctx, val)
		if err != nil {
			return err
		}
		if rewards, changed := bondDenomOnly(outstanding.Rewards, bondDenom); changed {
			outstanding.Rewards = rewards
			if err := dk.SetValidatorOutstandingRewards(ctx, val, outstanding); err != nil {
				return err
			}
		}
	}

	feePool, err := dk.FeePool.Get(ctx)
	if err != nil {
		return err
	}
	if pool, changed := bondDenomOnly(feePool.CommunityPool, bondDenom); changed {
		feePool.CommunityPool = pool
		if err := dk.FeePool.Set(ctx, feePool); err != nil {
			return err
		}
	}

	for _, module := range []string{distrtypes.ModuleName, authtypes.FeeCollectorName} {
		var other sdk.Coins
		for _, coin := range bk.GetAllBalances(ctx, ak.GetModuleAddress(module)) {
			if coin.Denom != bondDenom {
				other = append(other, coin)
			}
		}
		if other.Empty() {
			continue
		}
		if err := bk.SendCoinsFromModuleToModule(ctx, module, govtypes.ModuleName, other); err != nil {
			return err
		}
		if err := bk.BurnCoins(ctx, govtypes.ModuleName, other); err != nil {
			return err
		}
	}

	return nil
}

func bondDenomOnly(coins sdk.DecCoins, bondDenom string) (sdk.DecCoins, bool) {
	amount := coins.AmountOf(bondDenom)
	if len(coins) == 0 || (len(coins) == 1 && amount.IsPositive()) {
		return coins, false
	}
	if amount.IsZero() {
		return sdk.DecCoins{}, true
	}
	return sdk.DecCoins{sdk.NewDecCoinFromDec(bondDenom, amount)}, true
}

func UpdateExpeditedParams(ctx context.Context, gov govkeeper.Keeper) error {
	govParams, err := gov.Params.Get(ctx)
	if err != nil {
		return err
	}
	if len(govParams.MinDeposit) > 0 {
		minDeposit := govParams.MinDeposit[0]
		expeditedAmount := minDeposit.Amount.MulRaw(govv1.DefaultMinExpeditedDepositTokensRatio)
		govParams.ExpeditedMinDeposit = sdk.NewCoins(sdk.NewCoin(minDeposit.Denom, expeditedAmount))
	}
	threshold, err := math.LegacyNewDecFromStr(govParams.Threshold)
	if err != nil {
		return fmt.Errorf("invalid threshold string: %w", err)
	}
	expeditedThreshold, err := math.LegacyNewDecFromStr(govParams.ExpeditedThreshold)
	if err != nil {
		return fmt.Errorf("invalid expedited threshold string: %w", err)
	}
	if expeditedThreshold.LTE(threshold) {
		expeditedThreshold = threshold.Mul(DefaultThresholdRatio())
	}
	if expeditedThreshold.GT(math.LegacyOneDec()) {
		expeditedThreshold = math.LegacyOneDec()
	}
	govParams.ExpeditedThreshold = expeditedThreshold.String()
	if govParams.ExpeditedVotingPeriod != nil && govParams.VotingPeriod != nil && *govParams.ExpeditedVotingPeriod >= *govParams.VotingPeriod {
		votingPeriod := DurationToDec(*govParams.VotingPeriod)
		period := DecToDuration(DefaultPeriodRatio().Mul(votingPeriod))
		govParams.ExpeditedVotingPeriod = &period
	}
	if err := govParams.ValidateBasic(); err != nil {
		return err
	}
	return gov.Params.Set(ctx, govParams)
}

func DefaultThresholdRatio() math.LegacyDec {
	return govv1.DefaultExpeditedThreshold.Quo(govv1.DefaultThreshold)
}

func DefaultPeriodRatio() math.LegacyDec {
	return DurationToDec(govv1.DefaultExpeditedPeriod).Quo(DurationToDec(govv1.DefaultPeriod))
}

func DurationToDec(d time.Duration) math.LegacyDec {
	return math.LegacyMustNewDecFromStr(fmt.Sprintf("%f", d.Seconds()))
}

func DecToDuration(d math.LegacyDec) time.Duration {
	return time.Second * time.Duration(d.RoundInt64())
}
