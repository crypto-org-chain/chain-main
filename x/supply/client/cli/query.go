package cli

import (
	"fmt"
	"strings"

	"github.com/crypto-org-chain/chain-main/v8/x/supply/types"
	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/version"
)

// GetQueryCmd returns the parent command for all x/supply CLI query commands.
func GetQueryCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:                        types.ModuleName,
		Short:                      "Querying commands for the supply module",
		DisableFlagParsing:         true,
		SuggestionsMinimumDistance: 2,
		RunE:                       client.ValidateCmd,
	}

	cmd.AddCommand(
		GetCmdQueryTotalSupply(),
		GetCmdQuerySupplySummary(),
		GetCmdQueryReserveBurnStatus(),
		GetCmdQueryReserveBurnRecords(),
	)

	return cmd
}

func newQueryCmd(use, short, example string, args cobra.PositionalArgs, run func(*cobra.Command, client.Context, types.QueryClient) error) *cobra.Command {
	cmd := &cobra.Command{
		Use:     use,
		Short:   short,
		Example: strings.TrimSpace(fmt.Sprintf(example, version.AppName, types.ModuleName)),
		Args:    args,
		RunE: func(cmd *cobra.Command, _ []string) error {
			clientCtx, err := client.GetClientQueryContext(cmd)
			if err != nil {
				return err
			}
			return run(cmd, clientCtx, types.NewQueryClient(clientCtx))
		},
	}
	flags.AddQueryFlagsToCmd(cmd)
	return cmd
}

// GetCmdQueryTotalSupply returns command for total supply
func GetCmdQueryTotalSupply() *cobra.Command {
	return newQueryCmd("total", "Query the bank total supply of every denom", "$ %s query %s total", cobra.NoArgs,
		func(cmd *cobra.Command, clientCtx client.Context, qc types.QueryClient) error {
			res, err := qc.TotalSupply(cmd.Context(), types.NewSupplyRequest())
			if err != nil {
				return err
			}
			return clientCtx.PrintProto(res)
		})
}

// GetCmdQuerySupplySummary returns command for the supply summary
func GetCmdQuerySupplySummary() *cobra.Command {
	return newQueryCmd("summary", "Query bank supply, effective supply and the maximum supply", "$ %s query %s summary", cobra.NoArgs,
		func(cmd *cobra.Command, clientCtx client.Context, qc types.QueryClient) error {
			res, err := qc.SupplySummary(cmd.Context(), &types.QuerySupplySummaryRequest{})
			if err != nil {
				return err
			}
			return clientCtx.PrintProto(res)
		})
}

// GetCmdQueryReserveBurnStatus returns command for the reserve burn status
func GetCmdQueryReserveBurnStatus() *cobra.Command {
	return newQueryCmd("reserve-burn", "Query the Strategic Reserve burn configuration, progress and schedule", "$ %s query %s reserve-burn", cobra.NoArgs,
		func(cmd *cobra.Command, clientCtx client.Context, qc types.QueryClient) error {
			res, err := qc.ReserveBurnStatus(cmd.Context(), &types.QueryReserveBurnStatusRequest{})
			if err != nil {
				return err
			}
			return clientCtx.PrintProto(res)
		})
}

// GetCmdQueryReserveBurnRecords returns command for the executed reserve burns
func GetCmdQueryReserveBurnRecords() *cobra.Command {
	cmd := newQueryCmd("reserve-burn-records", "Query the executed Strategic Reserve burns", "$ %s query %s reserve-burn-records", cobra.NoArgs,
		func(cmd *cobra.Command, clientCtx client.Context, qc types.QueryClient) error {
			pageReq, err := client.ReadPageRequest(cmd.Flags())
			if err != nil {
				return err
			}
			res, err := qc.ReserveBurnRecords(cmd.Context(), &types.QueryReserveBurnRecordsRequest{Pagination: pageReq})
			if err != nil {
				return err
			}
			return clientCtx.PrintProto(res)
		})
	flags.AddPaginationFlagsToCmd(cmd, "reserve-burn-records")
	return cmd
}
