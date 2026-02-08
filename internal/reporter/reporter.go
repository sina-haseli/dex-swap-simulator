package reporter

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"dex-swap-simulator/internal/querier"
	"dex-swap-simulator/internal/simulator"
)

type ComparisonResult struct {
	PoolAddress       string  `json:"pool_address"`
	PoolType          string  `json:"pool_type"`
	InputToken        string  `json:"input_token"`
	OutputToken       string  `json:"output_token"`
	InputAmount       string  `json:"input_amount"`
	SimulatedOutput   string  `json:"simulated_output"`
	OnChainOutput     string  `json:"on_chain_output"`
	AbsoluteDiff      string  `json:"absolute_diff"`
	RelativeDeviation float64 `json:"relative_deviation_pct"`
	SignificantDev    bool    `json:"significant_deviation"`
	Error             string  `json:"error,omitempty"`
}

type SummaryReport struct {
	BlockNumber uint64             `json:"block_number"`
	Timestamp   string             `json:"timestamp"`
	Results     []ComparisonResult `json:"results"`
}

type PoolMeta struct {
	PoolAddress string
	PoolType    string
	InputToken  string
	OutputToken string
	InputAmount *big.Int
}

func CompareResults(simResult *simulator.SimulationResult, onChainResult *querier.OnChainResult, threshold float64, meta PoolMeta) ComparisonResult {
	result := ComparisonResult{
		PoolAddress: meta.PoolAddress,
		PoolType:    meta.PoolType,
		InputToken:  meta.InputToken,
		OutputToken: meta.OutputToken,
	}

	if meta.InputAmount != nil {
		result.InputAmount = meta.InputAmount.String()
	} else {
		result.InputAmount = "0"
	}

	if simResult != nil && simResult.Error != nil {
		result.Error = "simulation error: " + simResult.Error.Error()
		return result
	}
	if onChainResult != nil && onChainResult.Error != nil {
		result.Error = "on-chain error: " + onChainResult.Error.Error()
		return result
	}

	simOut := big.NewInt(0)
	if simResult != nil && simResult.AmountOut != nil {
		simOut = simResult.AmountOut
	}

	onChainOut := big.NewInt(0)
	if onChainResult != nil && onChainResult.AmountOut != nil {
		onChainOut = onChainResult.AmountOut
	}

	result.SimulatedOutput = simOut.String()
	result.OnChainOutput = onChainOut.String()

	diff := new(big.Int).Sub(simOut, onChainOut)
	diff.Abs(diff)
	result.AbsoluteDiff = diff.String()

	if onChainOut.Sign() == 0 {
		result.RelativeDeviation = 0
	} else {
		diffFloat := new(big.Float).SetInt(diff)
		onChainFloat := new(big.Float).SetInt(onChainOut)
		deviation := new(big.Float).Quo(diffFloat, onChainFloat)
		deviation.Mul(deviation, big.NewFloat(100))
		result.RelativeDeviation, _ = deviation.Float64()
	}

	result.SignificantDev = result.RelativeDeviation > threshold

	return result
}

func FormatHumanReadable(report SummaryReport) string {
	var sb strings.Builder

	sb.WriteString(fmt.Sprintf("=== DEX Swap Simulation Report ===\n"))
	sb.WriteString(fmt.Sprintf("Block Number: %d\n", report.BlockNumber))
	sb.WriteString(fmt.Sprintf("Timestamp:    %s\n", report.Timestamp))
	sb.WriteString(fmt.Sprintf("Results:      %d\n", len(report.Results)))
	sb.WriteString(strings.Repeat("-", 50) + "\n")

	for i, r := range report.Results {
		sb.WriteString(fmt.Sprintf("\n[Pool %d] %s (%s)\n", i+1, r.PoolAddress, r.PoolType))

		if r.Error != "" {
			sb.WriteString(fmt.Sprintf("  Error: %s\n", r.Error))
			sb.WriteString(fmt.Sprintf("  Input Token:     %s\n", r.InputToken))
			sb.WriteString(fmt.Sprintf("  Output Token:    %s\n", r.OutputToken))
			sb.WriteString(fmt.Sprintf("  Input Amount:    %s\n", r.InputAmount))
			continue
		}

		sb.WriteString(fmt.Sprintf("  Input Token:     %s\n", r.InputToken))
		sb.WriteString(fmt.Sprintf("  Output Token:    %s\n", r.OutputToken))
		sb.WriteString(fmt.Sprintf("  Input Amount:    %s\n", r.InputAmount))
		sb.WriteString(fmt.Sprintf("  Simulated Output: %s\n", r.SimulatedOutput))
		sb.WriteString(fmt.Sprintf("  On-Chain Output:  %s\n", r.OnChainOutput))
		sb.WriteString(fmt.Sprintf("  Absolute Diff:    %s\n", r.AbsoluteDiff))
		sb.WriteString(fmt.Sprintf("  Relative Deviation: %.6f%%\n", r.RelativeDeviation))

		if r.SignificantDev {
			sb.WriteString("  ⚠ SIGNIFICANT DEVIATION\n")
		}
	}

	return sb.String()
}

func SerializeResult(result ComparisonResult) ([]byte, error) {
	return json.Marshal(result)
}

func SerializeReport(report SummaryReport) ([]byte, error) {
	return json.Marshal(report)
}

func DeserializeResult(data []byte) (ComparisonResult, error) {
	var result ComparisonResult
	err := json.Unmarshal(data, &result)
	return result, err
}

func DeserializeReport(data []byte) (SummaryReport, error) {
	var report SummaryReport
	err := json.Unmarshal(data, &report)
	return report, err
}
