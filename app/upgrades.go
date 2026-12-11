package app

import (
	"bytes"
	"context"
	"fmt"
	"time"

	supplytypes "github.com/crypto-org-chain/chain-main/v8/x/supply/types"
	channelmigrationsv11 "github.com/lfdt-ibc/ibc-go/v11/modules/core/04-channel/migrations/v11"
	channeltypes "github.com/lfdt-ibc/ibc-go/v11/modules/core/04-channel/types"
	ibcexported "github.com/lfdt-ibc/ibc-go/v11/modules/core/exported"

	"cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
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
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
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
	// Any other type converts too: anyone can create a vesting account here before the upgrade, and no key controls a module address.
	baseAcc := authtypes.NewBaseAccount(addr, nil, acc.GetAccountNumber(), acc.GetSequence())
	macc := authtypes.NewModuleAccount(baseAcc, moduleName, perms...)
	if err := macc.Validate(); err != nil {
		return fmt.Errorf("module account %q: %w", moduleName, err)
	}
	ak.SetModuleAccount(ctx, macc)
	ctx.Logger().Info("converted account to module account", "module", moduleName, "address", addr.String(), "previous_type", fmt.Sprintf("%T", acc))
	return nil
}

func (app *ChainApp) RegisterUpgradeHandlers(cdc codec.BinaryCodec) {
	app.registerV9UpgradeHandler()
}

// ibc-go v11.2.1 keys NextSequenceSend by channel ID and aliases v1 channels for IBC v2, which v10 state lacks.
// MigrateStore stores 0 for a channel without a v1 key, so the upgrade fails rather than reset a send sequence.
func (app *ChainApp) migrateIBCChannelsV11(ctx sdk.Context) error {
	storeService := runtime.NewKVStoreService(app.keys[ibcexported.StoreKey])
	store := storeService.OpenKVStore(ctx)
	var err error
	app.IBCKeeper.ChannelKeeper.IterateChannels(ctx, func(ic channeltypes.IdentifiedChannel) bool {
		var bz []byte
		bz, err = store.Get(channelmigrationsv11.NextSequenceSendV1Key(ic.PortId, ic.ChannelId))
		if err == nil && len(bz) == 0 {
			err = fmt.Errorf("channel %s/%s has no v1 next send sequence", ic.PortId, ic.ChannelId)
		}
		return err != nil
	})
	if err != nil {
		return err
	}
	ctx.Logger().Info("v9: migrating ibc channels to v11 store layout")
	return channelmigrationsv11.MigrateStore(ctx, storeService, app.appCodec, app.IBCKeeper)
}

// The v9 binary must replace v8 at one height: its CometBFT accepts ML-DSA-65 keys and larger
// commit signatures that v8 rejects, so mixed binaries diverge on the same block.
func (app *ChainApp) registerV9UpgradeHandler() {
	app.UpgradeKeeper.SetUpgradeHandler(UpgradeV9PlanName, func(ctx context.Context, plan upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
		sdkCtx := sdk.UnwrapSDKContext(ctx)

		// The pool address was not blocked before v9; staking panics on burn if a plain account sits there.
		if err := EnsureModuleAccountIfExists(sdkCtx, app.AccountKeeper, stakingtypes.KeyRotationFeePoolName, authtypes.Burner); err != nil {
			return map[string]uint64{}, fmt.Errorf("v9 key rotation fee pool: %w", err)
		}
		// The escrow address is prefunded by a plain send before the upgrade, which creates a base account there.
		if err := EnsureModuleAccountIfExists(sdkCtx, app.AccountKeeper, supplytypes.ReserveBurnAccount, authtypes.Burner); err != nil {
			return map[string]uint64{}, fmt.Errorf("v9 reserve burn escrow: %w", err)
		}
		app.AccountKeeper.GetModuleAccount(ctx, supplytypes.ReserveBurnAccount)

		if err := app.migrateIBCChannelsV11(sdkCtx); err != nil {
			return map[string]uint64{}, fmt.Errorf("v9 ibc channel migration: %w", err)
		}

		sdkCtx.Logger().Info("v9: running module migrations...")
		m, err := app.ModuleManager.RunMigrations(ctx, app.configurator, fromVM)
		if err != nil {
			return map[string]uint64{}, err
		}

		for _, msg := range []sdk.Msg{&distrtypes.MsgDepositValidatorRewardsPool{}, &distrtypes.MsgFundCommunityPool{}} {
			if err := app.CircuitKeeper.DisableList.Set(ctx, sdk.MsgTypeURL(msg)); err != nil {
				return map[string]uint64{}, err
			}
		}

		bondDenom, err := app.StakingKeeper.BondDenom(ctx)
		if err != nil {
			return map[string]uint64{}, err
		}
		if err := RemoveNonBondDenomsFromDistribution(ctx, app.DistrKeeper, app.BankKeeper, app.AccountKeeper, bondDenom); err != nil {
			return map[string]uint64{}, err
		}

		if err := app.seedReserveBurn(sdkCtx, bondDenom); err != nil {
			return map[string]uint64{}, fmt.Errorf("v9 reserve burn: %w", err)
		}
		app.removeMintModuleAccount(sdkCtx)

		sdkCtx.Logger().Info("v9: upgrade completed", "plan", plan.Name, "version_map", m)
		return m, nil
	})

	upgradeInfo, err := app.UpgradeKeeper.ReadUpgradeInfoFromDisk()
	if err != nil {
		panic(fmt.Sprintf("failed to read upgrade info from disk %s", err))
	}
	if upgradeInfo.Name == UpgradeV9PlanName && !app.UpgradeKeeper.IsSkipHeight(upgradeInfo.Height) {
		// memiavl refuses unmounted trees: x/group's, those v7 and v8 unmounted without deleting, and x/mint's and x/inflation's.
		storeUpgrades := storetypes.StoreUpgrades{
			Deleted: []string{"group", "capability", "feeibc", "params", "nonfungibletokentransfer", "mint", "inflation"},
		}
		app.SetStoreLoader(upgradetypes.UpgradeStoreLoader(upgradeInfo.Height, &storeUpgrades))
	}
}

func RemoveNonBondDenomsFromDistribution(ctx context.Context, dk distrkeeper.Keeper, bk bankkeeper.Keeper, ak authkeeper.AccountKeeper, bondDenom string) error {
	logger := sdk.UnwrapSDKContext(ctx).Logger()

	type historicalRewards struct {
		val     sdk.ValAddress
		period  uint64
		rewards distrtypes.ValidatorHistoricalRewards
	}

	// strip all non-bond denom from historical rewards
	var historicals []historicalRewards
	var historicalRemoved sdk.DecCoins
	dk.IterateValidatorHistoricalRewards(ctx, func(val sdk.ValAddress, period uint64, rewards distrtypes.ValidatorHistoricalRewards) bool {
		if ratio, removed := splitBondDenom(rewards.CumulativeRewardRatio, bondDenom); !removed.Empty() {
			rewards.CumulativeRewardRatio = ratio
			historicals = append(historicals, historicalRewards{bytes.Clone(val), period, rewards})
			historicalRemoved = historicalRemoved.Add(removed...)
		}
		return false
	})
	for _, h := range historicals {
		if err := dk.SetValidatorHistoricalRewards(ctx, h.val, h.period, h.rewards); err != nil {
			return err
		}
	}
	logger.Info("v9: stripped non-bond denoms from validator historical rewards", "records", len(historicals), "denoms", denomsOf(historicalRemoved))

	var vals []sdk.ValAddress
	// Get all validators - using outstanding rewards from distribution module to not depend on staking.
	// Staking module -  GetAllValidators should match this list
	dk.IterateValidatorOutstandingRewards(ctx, func(val sdk.ValAddress, _ distrtypes.ValidatorOutstandingRewards) bool {
		vals = append(vals, bytes.Clone(val))
		return false
	})
	var currentCount, commissionCount, outstandingCount int
	var currentRemoved, commissionRemoved, outstandingRemoved sdk.DecCoins
	for _, val := range vals {
		// strip all non-bond denom from current rewards
		current, err := dk.GetValidatorCurrentRewards(ctx, val)
		if err != nil {
			return err
		}
		if rewards, removed := splitBondDenom(current.Rewards, bondDenom); !removed.Empty() {
			current.Rewards = rewards
			if err := dk.SetValidatorCurrentRewards(ctx, val, current); err != nil {
				return err
			}
			currentCount++
			currentRemoved = currentRemoved.Add(removed...)
		}

		// strip all non-bond denom from accumulated commission
		commission, err := dk.GetValidatorAccumulatedCommission(ctx, val)
		if err != nil {
			return err
		}
		if coins, removed := splitBondDenom(commission.Commission, bondDenom); !removed.Empty() {
			commission.Commission = coins
			if err := dk.SetValidatorAccumulatedCommission(ctx, val, commission); err != nil {
				return err
			}
			commissionCount++
			commissionRemoved = commissionRemoved.Add(removed...)
		}

		// strip all non-bond denom from outstanding rewards
		outstanding, err := dk.GetValidatorOutstandingRewards(ctx, val)
		if err != nil {
			return err
		}
		if rewards, removed := splitBondDenom(outstanding.Rewards, bondDenom); !removed.Empty() {
			outstanding.Rewards = rewards
			if err := dk.SetValidatorOutstandingRewards(ctx, val, outstanding); err != nil {
				return err
			}
			outstandingCount++
			outstandingRemoved = outstandingRemoved.Add(removed...)
		}
	}
	logger.Info("v9: stripped non-bond denoms from validator current rewards", "validators", len(vals), "records", currentCount, "removed", currentRemoved.String())
	logger.Info("v9: stripped non-bond denoms from validator accumulated commission", "validators", len(vals), "records", commissionCount, "removed", commissionRemoved.String())
	logger.Info("v9: stripped non-bond denoms from validator outstanding rewards", "validators", len(vals), "records", outstandingCount, "removed", outstandingRemoved.String())

	// strip all non-bond denom from community pool
	feePool, err := dk.FeePool.Get(ctx)
	if err != nil {
		return err
	}
	pool, poolRemoved := splitBondDenom(feePool.CommunityPool, bondDenom)
	if !poolRemoved.Empty() {
		feePool.CommunityPool = pool
		if err := dk.FeePool.Set(ctx, feePool); err != nil {
			return err
		}
	}
	logger.Info("v9: stripped non-bond denoms from community pool", "removed", poolRemoved.String())

	// burn all non-bond coins held by the distribution and fee collector module accounts
	// fee collector too: the upgrade runs in PreBlock, before BeginBlock allocates the previous block's fees to validators
	for _, module := range []string{distrtypes.ModuleName, authtypes.FeeCollectorName} {
		var other sdk.Coins
		for _, coin := range bk.GetAllBalances(ctx, ak.GetModuleAddress(module)) {
			if coin.Denom != bondDenom {
				other = append(other, coin)
			}
		}
		logger.Info("v9: burning non-bond coins held by module account", "module", module, "coins", other.String())
		if other.Empty() {
			continue
		}
		// gov module can burn coins so we send it there
		if err := bk.SendCoinsFromModuleToModule(ctx, module, govtypes.ModuleName, other); err != nil {
			return err
		}
		if err := bk.BurnCoins(ctx, govtypes.ModuleName, other); err != nil {
			return err
		}
	}

	return nil
}

func splitBondDenom(coins sdk.DecCoins, bondDenom string) (bond, other sdk.DecCoins) {
	for _, coin := range coins {
		if coin.Denom == bondDenom {
			bond = append(bond, coin)
		} else {
			other = append(other, coin)
		}
	}
	return bond, other
}

func denomsOf(coins sdk.DecCoins) []string {
	denoms := make([]string, len(coins))
	for i, coin := range coins {
		denoms[i] = coin.Denom
	}
	return denoms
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
