package orchestrator

import (
	"context"
	"fmt"
	"log"
	"math/big"
	"strings"
	"time"

	"dex-swap-simulator/internal/config"
	"dex-swap-simulator/internal/fetcher"
	"dex-swap-simulator/internal/querier"
	"dex-swap-simulator/internal/reporter"
	"dex-swap-simulator/internal/simulator"
)

type PoolFetcher interface {
	FetchPoolState(ctx context.Context, poolAddr string) (*fetcher.PoolState, error)
}

type SwapSimulatorIface interface {
	Simulate(poolState *fetcher.PoolState, tokenIn string, amountIn *big.Int) (*simulator.SimulationResult, error)
}

type OnChainQuerierIface interface {
	Query(ctx context.Context, poolAddr string, poolType fetcher.PoolType, tokenIn string, tokenOut string, amountIn *big.Int, tickSpacing int64) (*querier.OnChainResult, error)
}

type Orchestrator struct {
	fetcher   PoolFetcher
	simulator SwapSimulatorIface
	querier   OnChainQuerierIface
	config    *config.Config
}

func New(cfg *config.Config, f PoolFetcher, s SwapSimulatorIface, q OnChainQuerierIface) *Orchestrator {
	return &Orchestrator{
		fetcher:   f,
		simulator: s,
		querier:   q,
		config:    cfg,
	}
}

func (o *Orchestrator) RunAll(ctx context.Context, blockNumber uint64) reporter.SummaryReport {
	report := reporter.SummaryReport{
		BlockNumber: blockNumber,
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
		Results:     make([]reporter.ComparisonResult, 0, len(o.config.PoolAddresses)),
	}

	for _, poolAddr := range o.config.PoolAddresses {
		result := o.processPool(ctx, poolAddr)
		report.Results = append(report.Results, result)
	}

	return report
}

func (o *Orchestrator) processPool(ctx context.Context, poolAddr string) reporter.ComparisonResult {
	meta := reporter.PoolMeta{
		PoolAddress: poolAddr,
		InputToken:  o.config.InputTokenAddress,
		OutputToken: o.config.OutputTokenAddress,
		InputAmount: o.config.InputAmount,
	}

	poolState, err := o.fetcher.FetchPoolState(ctx, poolAddr)
	if err != nil {
		log.Printf("ERROR: failed to fetch pool state for %s: %v", poolAddr, err)
		meta.PoolType = "Unknown"
		return reporter.ComparisonResult{
			PoolAddress: meta.PoolAddress,
			PoolType:    meta.PoolType,
			InputToken:  meta.InputToken,
			OutputToken: meta.OutputToken,
			InputAmount: formatAmount(meta.InputAmount),
			Error:       fmt.Sprintf("fetch error: %v", err),
		}
	}

	meta.PoolType = poolState.PoolType.String()

	tokenIn := strings.ToLower(o.config.InputTokenAddress)
	var tokenOut string
	switch tokenIn {
	case strings.ToLower(poolState.Token0):
		tokenOut = poolState.Token1
	case strings.ToLower(poolState.Token1):
		tokenOut = poolState.Token0
	default:
		log.Printf("ERROR: input token %s does not match pool tokens (%s, %s) for pool %s",
			o.config.InputTokenAddress, poolState.Token0, poolState.Token1, poolAddr)
		return reporter.ComparisonResult{
			PoolAddress: meta.PoolAddress,
			PoolType:    meta.PoolType,
			InputToken:  meta.InputToken,
			OutputToken: meta.OutputToken,
			InputAmount: formatAmount(meta.InputAmount),
			Error:       fmt.Sprintf("input token %s does not match pool tokens (%s, %s)", o.config.InputTokenAddress, poolState.Token0, poolState.Token1),
		}
	}

	simResult, err := o.simulator.Simulate(poolState, o.config.InputTokenAddress, o.config.InputAmount)
	if err != nil {
		log.Printf("ERROR: simulation failed for pool %s: %v", poolAddr, err)
		return reporter.ComparisonResult{
			PoolAddress: meta.PoolAddress,
			PoolType:    meta.PoolType,
			InputToken:  meta.InputToken,
			OutputToken: meta.OutputToken,
			InputAmount: formatAmount(meta.InputAmount),
			Error:       fmt.Sprintf("simulation error: %v", err),
		}
	}

	tickSpacing := poolState.TickSpacing
	onChainResult, err := o.querier.Query(ctx, poolAddr, poolState.PoolType, tokenIn, tokenOut, o.config.InputAmount, tickSpacing)
	if err != nil {
		log.Printf("ERROR: on-chain query failed for pool %s: %v", poolAddr, err)
		return reporter.ComparisonResult{
			PoolAddress: meta.PoolAddress,
			PoolType:    meta.PoolType,
			InputToken:  meta.InputToken,
			OutputToken: meta.OutputToken,
			InputAmount: formatAmount(meta.InputAmount),
			Error:       fmt.Sprintf("on-chain query error: %v", err),
		}
	}

	return reporter.CompareResults(simResult, onChainResult, o.config.DeviationThreshold, meta)
}

func formatAmount(amount *big.Int) string {
	if amount == nil {
		return "0"
	}
	return amount.String()
}
