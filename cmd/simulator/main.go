package main

import (
	"context"
	"fmt"
	"os"

	"dex-swap-simulator/internal/config"
	"dex-swap-simulator/internal/fetcher"
	"dex-swap-simulator/internal/orchestrator"
	"dex-swap-simulator/internal/querier"
	"dex-swap-simulator/internal/reporter"
	"dex-swap-simulator/internal/rpc"
	"dex-swap-simulator/internal/simulator"
)

func main() {
	os.Exit(run())
}

func run() int {
	cfg, err := config.LoadConfig(nil, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to load configuration: %v\n", err)
		return 1
	}

	ctx := context.Background()

	rpcClient, err := rpc.NewRPCClient(cfg.RPCURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create RPC client: %v\n", err)
		return 1
	}

	blockNumber, err := rpcClient.HealthCheck(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: RPC health check failed: %v\n", err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "Connected to RPC. Current block number: %d\n", blockNumber)

	poolFetcher := fetcher.NewPoolStateFetcher(rpcClient)
	swapSimulator := &simulator.SwapSimulator{}
	onChainQuerier, err := querier.NewOnChainQuerier(rpcClient)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create on-chain querier: %v\n", err)
		return 1
	}

	orch := orchestrator.New(cfg, poolFetcher, swapSimulator, onChainQuerier)

	report := orch.RunAll(ctx, blockNumber)

	humanReadable := reporter.FormatHumanReadable(report)
	fmt.Fprint(os.Stderr, humanReadable)

	jsonData, err := reporter.SerializeReport(report)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to serialize report to JSON: %v\n", err)
		return 1
	}

	if cfg.OutputFile != "" {
		if err := os.WriteFile(cfg.OutputFile, jsonData, 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Error: failed to write JSON to file %q: %v\n", cfg.OutputFile, err)
			return 1
		}
		fmt.Fprintf(os.Stderr, "JSON report written to %s\n", cfg.OutputFile)
	} else {
		fmt.Fprintln(os.Stdout, string(jsonData))
	}

	return 0
}
