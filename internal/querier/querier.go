package querier

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"

	"dex-swap-simulator/internal/fetcher"
	"dex-swap-simulator/internal/rpc"
)

const AerodromeSlipStreamQuoterAddress = "0x254cF9E1E6e233aa1AC962CB9B05b2cfeAaE15b0"

type OnChainQuerier struct {
	rpcClient *rpc.RPCClient
}

type OnChainResult struct {
	AmountOut *big.Int
	Error     error
}

func NewOnChainQuerier(rpcClient *rpc.RPCClient) (*OnChainQuerier, error) {
	if rpcClient == nil {
		return nil, fmt.Errorf("rpcClient is nil")
	}
	return &OnChainQuerier{rpcClient: rpcClient}, nil
}

func (q *OnChainQuerier) Query(
	ctx context.Context,
	poolAddr string,
	poolType fetcher.PoolType,
	tokenIn string,
	tokenOut string,
	amountIn *big.Int,
	tickSpacing int64,
) (*OnChainResult, error) {
	if q.rpcClient == nil {
		return nil, fmt.Errorf("rpcClient is nil")
	}
	if !common.IsHexAddress(poolAddr) {
		return nil, fmt.Errorf("invalid pool address %q: not a valid hex address", poolAddr)
	}
	if !common.IsHexAddress(tokenIn) {
		return nil, fmt.Errorf("invalid tokenIn address %q: not a valid hex address", tokenIn)
	}
	if !common.IsHexAddress(tokenOut) {
		return nil, fmt.Errorf("invalid tokenOut address %q: not a valid hex address", tokenOut)
	}
	if amountIn == nil || amountIn.Sign() <= 0 {
		return nil, fmt.Errorf("amountIn must be a positive value")
	}

	switch poolType {
	case fetcher.PoolTypeV2:
		return q.queryV2(ctx, poolAddr, tokenIn, amountIn)
	case fetcher.PoolTypeSlipStream:
		return q.querySlipStream(ctx, tokenIn, tokenOut, amountIn, tickSpacing)
	default:
		return nil, fmt.Errorf("unsupported pool type: %d", poolType)
	}
}

func (q *OnChainQuerier) queryV2(ctx context.Context, poolAddr string, tokenIn string, amountIn *big.Int) (*OnChainResult, error) {
	addr := common.HexToAddress(poolAddr)

	calldata, err := buildV2Calldata(amountIn, tokenIn)
	if err != nil {
		return nil, fmt.Errorf("failed to build V2 calldata for pool %s: %w", poolAddr, err)
	}

	result, err := q.rpcClient.Client().CallContract(ctx, ethereum.CallMsg{
		To:   &addr,
		Data: calldata,
	}, nil)
	if err != nil {
		return &OnChainResult{
			Error: fmt.Errorf("V2 getAmountOut call failed on pool %s (tokenIn=%s, amountIn=%s): %w",
				poolAddr, tokenIn, amountIn.String(), err),
		}, nil
	}

	amountOut, err := decodeUint256(result)
	if err != nil {
		return &OnChainResult{
			Error: fmt.Errorf("failed to decode V2 getAmountOut response from pool %s: %w", poolAddr, err),
		}, nil
	}

	return &OnChainResult{AmountOut: amountOut}, nil
}

func (q *OnChainQuerier) querySlipStream(ctx context.Context, tokenIn string, tokenOut string, amountIn *big.Int, tickSpacing int64) (*OnChainResult, error) {
	quoterAddr := common.HexToAddress(AerodromeSlipStreamQuoterAddress)

	calldata, err := buildSlipStreamCalldata(tokenIn, tokenOut, amountIn, tickSpacing)
	if err != nil {
		return nil, fmt.Errorf("failed to build SlipStream quoter calldata: %w", err)
	}

	result, err := q.rpcClient.Client().CallContract(ctx, ethereum.CallMsg{
		To:   &quoterAddr,
		Data: calldata,
	}, nil)
	if err != nil {
		return &OnChainResult{
			Error: fmt.Errorf("SlipStream quoteExactInputSingle call failed (quoter=%s, tokenIn=%s, tokenOut=%s, amountIn=%s, tickSpacing=%d): %w",
				AerodromeSlipStreamQuoterAddress, tokenIn, tokenOut, amountIn.String(), tickSpacing, err),
		}, nil
	}

	amountOut, err := decodeFirstUint256(result)
	if err != nil {
		return &OnChainResult{
			Error: fmt.Errorf("failed to decode SlipStream quoter response: %w", err),
		}, nil
	}

	return &OnChainResult{AmountOut: amountOut}, nil
}

func buildV2Calldata(amountIn *big.Int, tokenIn string) ([]byte, error) {
	uint256Type, err := abi.NewType("uint256", "", nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create uint256 ABI type: %w", err)
	}
	addressType, err := abi.NewType("address", "", nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create address ABI type: %w", err)
	}

	args := abi.Arguments{
		{Type: uint256Type},
		{Type: addressType},
	}

	packed, err := args.Pack(amountIn, common.HexToAddress(tokenIn))
	if err != nil {
		return nil, fmt.Errorf("failed to ABI-encode V2 getAmountOut args: %w", err)
	}

	selector := selectorGetAmountOut()

	calldata := make([]byte, 4+len(packed))
	copy(calldata[:4], selector)
	copy(calldata[4:], packed)

	return calldata, nil
}

func buildSlipStreamCalldata(tokenIn string, tokenOut string, amountIn *big.Int, tickSpacing int64) ([]byte, error) {
	tupleType, err := abi.NewType("tuple", "", []abi.ArgumentMarshaling{
		{Name: "tokenIn", Type: "address"},
		{Name: "tokenOut", Type: "address"},
		{Name: "amountIn", Type: "uint256"},
		{Name: "tickSpacing", Type: "int24"},
		{Name: "sqrtPriceLimitX96", Type: "uint160"},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create tuple ABI type for quoter params: %w", err)
	}

	args := abi.Arguments{{Type: tupleType}}

	type QuoteParams struct {
		TokenIn           common.Address
		TokenOut          common.Address
		AmountIn          *big.Int
		TickSpacing       *big.Int
		SqrtPriceLimitX96 *big.Int
	}

	params := QuoteParams{
		TokenIn:           common.HexToAddress(tokenIn),
		TokenOut:          common.HexToAddress(tokenOut),
		AmountIn:          amountIn,
		TickSpacing:       big.NewInt(tickSpacing),
		SqrtPriceLimitX96: big.NewInt(0), // No price limit
	}

	packed, err := args.Pack(params)
	if err != nil {
		return nil, fmt.Errorf("failed to ABI-encode SlipStream quoter params: %w", err)
	}

	selector := selectorQuoteExactInputSingle()

	calldata := make([]byte, 4+len(packed))
	copy(calldata[:4], selector)
	copy(calldata[4:], packed)

	return calldata, nil
}

func decodeUint256(data []byte) (*big.Int, error) {
	if len(data) < 32 {
		return nil, fmt.Errorf("expected at least 32 bytes, got %d", len(data))
	}
	uint256Type, _ := abi.NewType("uint256", "", nil)
	args := abi.Arguments{{Type: uint256Type}}
	decoded, err := args.Unpack(data[:32])
	if err != nil {
		return nil, fmt.Errorf("failed to ABI-decode uint256: %w", err)
	}
	return decoded[0].(*big.Int), nil
}

func decodeFirstUint256(data []byte) (*big.Int, error) {
	if len(data) < 32 {
		return nil, fmt.Errorf("expected at least 32 bytes, got %d", len(data))
	}
	uint256Type, _ := abi.NewType("uint256", "", nil)
	args := abi.Arguments{{Type: uint256Type}}
	decoded, err := args.Unpack(data[:32])
	if err != nil {
		return nil, fmt.Errorf("failed to ABI-decode first uint256: %w", err)
	}
	return decoded[0].(*big.Int), nil
}

func selectorGetAmountOut() []byte {
	// keccak256("getAmountOut(uint256,address)") first 4 bytes
	// Computed via: crypto.Keccak256([]byte("getAmountOut(uint256,address)"))[:4]
	return []byte{0xf1, 0x40, 0xa3, 0x5a}
}

// selectorQuoteExactInputSingle returns the 4-byte function selector for
// quoteExactInputSingle((address,address,uint256,int24,uint160)).
func selectorQuoteExactInputSingle() []byte {
	// keccak256("quoteExactInputSingle((address,address,uint256,int24,uint160))") first 4 bytes
	// Computed via: crypto.Keccak256([]byte("quoteExactInputSingle((address,address,uint256,int24,uint160))"))[:4]
	return []byte{0x9e, 0x7d, 0xef, 0xe6}
}
