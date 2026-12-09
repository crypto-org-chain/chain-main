package keeper

import (
	"context"

	"github.com/crypto-org-chain/chain-main/v8/x/supply/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/types/query"
)

var _ types.QueryServer = Keeper{}

// TotalSupply implements the Query/TotalSupply gRPC method
func (k Keeper) TotalSupply(ctx context.Context, _ *types.SupplyRequest) (*types.SupplyResponse, error) {
	return &types.SupplyResponse{Supply: k.GetTotalSupply(ctx)}, nil
}

// ReserveBurnStatus implements the Query/ReserveBurnStatus gRPC method.
func (k Keeper) ReserveBurnStatus(ctx context.Context, _ *types.QueryReserveBurnStatusRequest) (*types.QueryReserveBurnStatusResponse, error) {
	cfg, found, err := k.GetBurnConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		zero := math.ZeroInt()
		return &types.QueryReserveBurnStatusResponse{
			TotalEscrowed: zero, TotalBurned: zero, Escrow: zero, Remaining: zero,
			FundingShortfall: zero, NextDueAmount: zero,
		}, nil
	}
	bondDenom, err := k.stakingKeeper.BondDenom(ctx)
	if err != nil {
		return nil, err
	}
	totalBurned, err := k.GetTotalBurned(ctx)
	if err != nil {
		return nil, err
	}
	nextSeq, err := k.NextBurnSeq.Get(ctx)
	if err != nil {
		return nil, err
	}

	blockTime := sdkBlockTime(ctx)
	schedule := make([]types.BurnSlot, 0, cfg.LastSeq-cfg.FirstSeq+1)
	for seq := cfg.FirstSeq; seq <= cfg.LastSeq; seq++ {
		slot := types.BurnSlot{Seq: seq, DueTime: cfg.DueTime(seq), Status: types.BurnSlotStatus_BURN_SLOT_STATUS_FUTURE}
		switch {
		case seq < nextSeq:
			slot.Status = types.BurnSlotStatus_BURN_SLOT_STATUS_DONE
		case slot.DueTime <= blockTime:
			slot.Status = types.BurnSlotStatus_BURN_SLOT_STATUS_DUE
		}
		schedule = append(schedule, slot)
	}

	resp := &types.QueryReserveBurnStatusResponse{
		Config:           &cfg,
		TotalEscrowed:    cfg.TotalEscrowed(),
		TotalBurned:      totalBurned,
		Escrow:           k.Escrow(ctx, bondDenom),
		Remaining:        math.MaxInt(math.ZeroInt(), cfg.TotalToBurn.Sub(totalBurned)),
		FundingShortfall: cfg.FundingShortfall(),
		NextSeq:          nextSeq,
		NextDueAmount:    math.ZeroInt(),
		Schedule:         schedule,
	}
	if nextSeq <= cfg.LastSeq {
		resp.NextDueTime = cfg.DueTime(nextSeq)
		resp.NextDueAmount = cfg.AmountPerBurn
	}
	return resp, nil
}

// ReserveBurnRecords implements the Query/ReserveBurnRecords gRPC method.
func (k Keeper) ReserveBurnRecords(ctx context.Context, req *types.QueryReserveBurnRecordsRequest) (*types.QueryReserveBurnRecordsResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "empty request")
	}
	records, pageRes, err := query.CollectionPaginate(ctx, k.BurnRecords, req.Pagination,
		func(_ uint32, r types.BurnRecord) (types.BurnRecord, error) { return r, nil })
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	return &types.QueryReserveBurnRecordsResponse{Records: records, Pagination: pageRes}, nil
}

// SupplySummary implements the Query/SupplySummary gRPC method.
func (k Keeper) SupplySummary(ctx context.Context, _ *types.QuerySupplySummaryRequest) (*types.QuerySupplySummaryResponse, error) {
	bondDenom, err := k.stakingKeeper.BondDenom(ctx)
	if err != nil {
		return nil, err
	}
	totalBurned, err := k.GetTotalBurned(ctx)
	if err != nil {
		return nil, err
	}
	effective, bankSupply, burnAddrBalance := k.EffectiveSupply(ctx, bondDenom)
	resp := &types.QuerySupplySummaryResponse{
		Denom:              bondDenom,
		TotalSupply:        bankSupply,
		BurnAddress:        types.BurnAddress().String(),
		BurnAddressBalance: burnAddrBalance,
		EffectiveSupply:    effective,
		ReserveEscrow:      k.Escrow(ctx, bondDenom),
		TotalReserveBurned: totalBurned,
	}

	cfg, found, err := k.GetBurnConfig(ctx)
	if err != nil {
		return nil, err
	}
	if found {
		maxSupply := cfg.MaxSupply(totalBurned)
		headroom := maxSupply.Sub(effective)
		anchor := cfg.MaxSupplyAnchor
		resp.MaxSupply = &maxSupply
		resp.MaxSupplyAnchor = &anchor
		resp.Headroom = &headroom
	}
	return resp, nil
}
