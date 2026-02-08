package simulator

import (
	"errors"
	"math/big"
	"strings"

	"github.com/KyberNetwork/kyberswap-dex-lib/pkg/source/pool"

	"dex-swap-simulator/internal/fetcher"
)

type SwapSimulator struct{}

type SimulationResult struct {
	AmountOut *big.Int
	Gas       int64
	Error     error
}

func (s *SwapSimulator) Simulate(poolState *fetcher.PoolState, tokenIn string, amountIn *big.Int) (*SimulationResult, error) {
	if poolState == nil {
		return nil, errors.New("poolState is nil")
	}
	if poolState.Pool == nil {
		return nil, errors.New("poolState.Pool is nil")
	}

	tokenInLower := strings.ToLower(tokenIn)
	token0Lower := strings.ToLower(poolState.Token0)
	token1Lower := strings.ToLower(poolState.Token1)

	var tokenOut string
	switch tokenInLower {
	case token0Lower:
		tokenOut = poolState.Token1
	case token1Lower:
		tokenOut = poolState.Token0
	default:
		return nil, errors.New("tokenIn does not match Token0 or Token1 of the pool")
	}

	params := pool.CalcAmountOutParams{
		TokenAmountIn: pool.TokenAmount{
			Token:  tokenInLower,
			Amount: amountIn,
		},
		TokenOut: tokenOut,
	}

	result, err := poolState.Pool.CalcAmountOut(params)
	if err != nil {
		return &SimulationResult{
			Error: err,
		}, nil
	}

	var amountOut *big.Int
	if result.TokenAmountOut != nil {
		amountOut = result.TokenAmountOut.Amount
	}

	return &SimulationResult{
		AmountOut: amountOut,
		Gas:       result.Gas,
	}, nil
}
