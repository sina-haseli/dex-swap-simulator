package config

import (
	"flag"
	"fmt"
	"math/big"
	"os"
	"strconv"
	"strings"
)

var DefaultPoolAddresses = []string{
	"0xb2cc224c1c9fee385f8ad6a55b4d94e92359dc59", // SlipStream 0.05%
	"0xcdac0d6c6c59727a65f871236188350531885c43", // V2
	"0xdbc6998296caa1652a810dc8d3baf4a8294330f1", // SlipStream 0.01%
}

const (
	// DefaultInputTokenAddress is the WETH address on Base.
	DefaultInputTokenAddress = "0x4200000000000000000000000000000000000006"
	// DefaultOutputTokenAddress is the USDC address on Base.
	DefaultOutputTokenAddress = "0x833589fCD6eDb6E08f4c7C32D4f71b54bdA02913"
	// DefaultInputAmount is 1 ETH in wei (1e18).
	DefaultInputAmount = "1000000000000000000"
	// DefaultDeviationThreshold is 0.1%.
	DefaultDeviationThreshold = 0.1
)

type Config struct {
	RPCURL             string
	PoolAddresses      []string
	InputTokenAddress  string
	OutputTokenAddress string
	InputAmount        *big.Int
	DeviationThreshold float64 
	OutputFile         string  
}

func LoadConfig(fs *flag.FlagSet, args []string) (*Config, error) {
	if fs == nil {
		fs = flag.NewFlagSet("simulator", flag.ContinueOnError)
		args = os.Args[1:]
	}

	var (
		poolsFlag       string
		inputTokenFlag  string
		outputTokenFlag string
		inputAmountFlag string
		outputFileFlag  string
	)

	fs.StringVar(&poolsFlag, "pools", "", "comma-separated list of pool addresses")
	fs.StringVar(&inputTokenFlag, "input-token", "", "input token address")
	fs.StringVar(&outputTokenFlag, "output-token", "", "output token address")
	fs.StringVar(&inputAmountFlag, "input-amount", "", "input amount in wei")
	fs.StringVar(&outputFileFlag, "output", "", "file path for JSON output (default: stdout)")

	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("failed to parse flags: %w", err)
	}

	cfg := &Config{}

	cfg.RPCURL = os.Getenv("RPC_URL")
	if cfg.RPCURL == "" {
		return nil, fmt.Errorf("RPC_URL environment variable is required")
	}

	thresholdStr := os.Getenv("DEVIATION_THRESHOLD")
	if thresholdStr == "" {
		cfg.DeviationThreshold = DefaultDeviationThreshold
	} else {
		threshold, err := strconv.ParseFloat(thresholdStr, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid DEVIATION_THRESHOLD value %q: %w", thresholdStr, err)
		}
		if threshold < 0 {
			return nil, fmt.Errorf("DEVIATION_THRESHOLD must be non-negative, got %f", threshold)
		}
		cfg.DeviationThreshold = threshold
	}

	if poolsFlag != "" {
		pools := strings.Split(poolsFlag, ",")
		cfg.PoolAddresses = make([]string, 0, len(pools))
		for _, p := range pools {
			trimmed := strings.TrimSpace(p)
			if trimmed != "" {
				cfg.PoolAddresses = append(cfg.PoolAddresses, trimmed)
			}
		}
	} else {
		cfg.PoolAddresses = make([]string, len(DefaultPoolAddresses))
		copy(cfg.PoolAddresses, DefaultPoolAddresses)
	}

	if inputTokenFlag != "" {
		cfg.InputTokenAddress = inputTokenFlag
	} else {
		cfg.InputTokenAddress = DefaultInputTokenAddress
	}

	if outputTokenFlag != "" {
		cfg.OutputTokenAddress = outputTokenFlag
	} else {
		cfg.OutputTokenAddress = DefaultOutputTokenAddress
	}

	cfg.OutputFile = outputFileFlag

	amountStr := DefaultInputAmount
	if inputAmountFlag != "" {
		amountStr = inputAmountFlag
	}

	amount := new(big.Int)
	_, ok := amount.SetString(amountStr, 10)
	if !ok {
		return nil, fmt.Errorf("invalid input amount %q: must be a valid decimal integer", amountStr)
	}
	if amount.Sign() <= 0 {
		return nil, fmt.Errorf("input amount must be positive, got %s", amount.String())
	}
	cfg.InputAmount = amount

	return cfg, nil
}
