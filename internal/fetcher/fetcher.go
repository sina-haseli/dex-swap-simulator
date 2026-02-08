package fetcher

import (
	"context"
	"fmt"
	"math/big"
	"strings"

	"github.com/KyberNetwork/ethrpc"
	"github.com/KyberNetwork/kyberswap-dex-lib/pkg/entity"
	velodromev2 "github.com/KyberNetwork/kyberswap-dex-lib/pkg/liquidity-source/velodrome-v2"
	"github.com/KyberNetwork/kyberswap-dex-lib/pkg/source/pool"
	"github.com/KyberNetwork/kyberswap-dex-lib/pkg/source/slipstream"
	"github.com/KyberNetwork/kyberswap-dex-lib/pkg/valueobject"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/goccy/go-json"
	"github.com/holiman/uint256"

	"dex-swap-simulator/internal/rpc"
)

type PoolType int

const (
	PoolTypeV2         PoolType = iota // Velodrome V2-style constant-product or stable swap pool.
	PoolTypeSlipStream                 // Aerodrome concentrated liquidity pool (Uniswap V3-style).
)

func (pt PoolType) String() string {
	switch pt {
	case PoolTypeV2:
		return "V2"
	case PoolTypeSlipStream:
		return "SlipStream"
	default:
		return "Unknown"
	}
}

const (
	AerodromeV2FactoryAddress = "0x420DD381b31aEf6683db6B902084cB0FFECe40Da" // Aerodrome V2 pool factory on Base.
	AerodromeV2FeePrecision   = 10000                                        // Fee precision for Aerodrome V2.
	MulticallV3Address        = "0xcA11bde05977b3631167028862bE2a173976CA11" // Multicall3 contract on Base.
	tickBitmapWordRange       = 128                                          // Words around current tick to scan.
)

var BaseChainID = valueobject.ChainIDBase

var (
	selectorStable      = []byte{0x22, 0xbe, 0x3d, 0xe1} // stable() -> bool
	selectorTickSpacing = []byte{0xd0, 0xc9, 0x3a, 0x7c} // tickSpacing() -> int24
	selectorToken0      = []byte{0x0d, 0xfe, 0x16, 0x81} // token0() -> address
	selectorToken1      = []byte{0xd2, 0x12, 0x20, 0xa7} // token1() -> address
	selectorDecimals    = []byte{0x31, 0x3c, 0xe5, 0x67} // decimals() -> uint8
	selectorTickBitmap  = []byte{0x51, 0x39, 0xf2, 0xc9} // tickBitmap(int16) -> uint256
	selectorTicks       = []byte{0xf3, 0x0d, 0xba, 0x93} // ticks(int24) -> tuple
)

type PoolState struct {
	Address     string
	PoolType    PoolType
	Token0      string
	Token1      string
	TickSpacing int64 // Only populated for SlipStream pools; 0 for V2.
	Pool        pool.IPoolSimulator
}

type slipStreamExtra struct {
	Liquidity    *big.Int         `json:"liquidity"`
	SqrtPriceX96 *big.Int         `json:"sqrtPriceX96"`
	TickSpacing  uint64           `json:"tickSpacing"`
	FeeTier      uint64           `json:"feeTier"`
	Tick         *big.Int         `json:"tick"`
	Ticks        []slipStreamTick `json:"ticks"`
}

type slipStreamTick struct {
	Index          int      `json:"index"`
	LiquidityGross *big.Int `json:"liquidityGross"`
	LiquidityNet   *big.Int `json:"liquidityNet"`
}

type v2PoolStaticExtra struct {
	FeePrecision uint64       `json:"feePrecision"`
	Decimal0     *uint256.Int `json:"decimal0"`
	Decimal1     *uint256.Int `json:"decimal1"`
	Stable       bool         `json:"stable"`
}

type PoolStateFetcher struct {
	rpcClient *rpc.RPCClient
}

func NewPoolStateFetcher(rpcClient *rpc.RPCClient) *PoolStateFetcher {
	return &PoolStateFetcher{rpcClient: rpcClient}
}

func (f *PoolStateFetcher) DetectPoolType(ctx context.Context, poolAddr string) (PoolType, error) {
	if !common.IsHexAddress(poolAddr) {
		return 0, fmt.Errorf("invalid pool address %q: not a valid hex address", poolAddr)
	}
	addr := common.HexToAddress(poolAddr)
	client := f.rpcClient.Client()
	if _, err := client.CallContract(ctx, ethereum.CallMsg{To: &addr, Data: selectorStable}, nil); err == nil {
		return PoolTypeV2, nil
	}
	if _, err := client.CallContract(ctx, ethereum.CallMsg{To: &addr, Data: selectorTickSpacing}, nil); err == nil {
		return PoolTypeSlipStream, nil
	}
	return 0, fmt.Errorf("unrecognized pool type at address %s: neither stable() nor tickSpacing() call succeeded", poolAddr)
}

func (f *PoolStateFetcher) FetchPoolState(ctx context.Context, poolAddr string) (*PoolState, error) {
	if !common.IsHexAddress(poolAddr) {
		return nil, fmt.Errorf("invalid pool address %q: not a valid hex address", poolAddr)
	}
	poolType, err := f.DetectPoolType(ctx, poolAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to detect pool type for %s: %w", poolAddr, err)
	}
	switch poolType {
	case PoolTypeV2:
		return f.fetchV2PoolState(ctx, poolAddr)
	case PoolTypeSlipStream:
		return f.fetchSlipStreamPoolState(ctx, poolAddr)
	default:
		return nil, fmt.Errorf("unsupported pool type %d for pool %s", poolType, poolAddr)
	}
}

func (f *PoolStateFetcher) fetchV2PoolState(ctx context.Context, poolAddr string) (*PoolState, error) {
	token0, token1, err := f.fetchTokenAddresses(ctx, poolAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch token addresses for V2 pool %s: %w", poolAddr, err)
	}
	stable, err := f.fetchStableFlag(ctx, poolAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch stable flag for V2 pool %s: %w", poolAddr, err)
	}
	decimals0, err := f.fetchTokenDecimals(ctx, token0)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch decimals for token0 %s of V2 pool %s: %w", token0, poolAddr, err)
	}
	decimals1, err := f.fetchTokenDecimals(ctx, token1)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch decimals for token1 %s of V2 pool %s: %w", token1, poolAddr, err)
	}

	dec0 := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals0)), nil)
	dec1 := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals1)), nil)
	dec0U256, overflow := uint256.FromBig(dec0)
	if overflow {
		return nil, fmt.Errorf("decimal0 overflow for V2 pool %s", poolAddr)
	}
	dec1U256, overflow := uint256.FromBig(dec1)
	if overflow {
		return nil, fmt.Errorf("decimal1 overflow for V2 pool %s", poolAddr)
	}

	staticExtra, err := json.Marshal(v2PoolStaticExtra{
		FeePrecision: AerodromeV2FeePrecision, Decimal0: dec0U256, Decimal1: dec1U256, Stable: stable,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal V2 static extra for pool %s: %w", poolAddr, err)
	}

	poolAddress := strings.ToLower(poolAddr)
	entityPool := entity.Pool{
		Address: poolAddress, Exchange: "aerodrome-v2", Type: "velodrome-v2",
		Tokens: []*entity.PoolToken{
			{Address: strings.ToLower(token0), Decimals: decimals0, Swappable: true},
			{Address: strings.ToLower(token1), Decimals: decimals1, Swappable: true},
		},
		Reserves: entity.PoolReserves{"0", "0"}, StaticExtra: string(staticExtra),
	}

	ethrpcClient := ethrpc.NewWithClient(f.rpcClient.Client()).
		SetMulticallContract(common.HexToAddress(MulticallV3Address))
	tracker, err := velodromev2.NewPoolTracker(
		&velodromev2.Config{DexID: "aerodrome-v2", FeePrecision: AerodromeV2FeePrecision, FactoryAddress: AerodromeV2FactoryAddress},
		ethrpcClient,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create V2 pool tracker for pool %s: %w", poolAddr, err)
	}

	updatedPool, err := tracker.GetNewPoolState(ctx, entityPool, pool.GetNewPoolStateParams{})
	if err != nil {
		return nil, fmt.Errorf("failed to fetch V2 pool state for %s: %w", poolAddr, err)
	}

	simulator, err := velodromev2.NewPoolSimulator(updatedPool)
	if err != nil {
		return nil, fmt.Errorf("failed to create V2 pool simulator for %s: %w", poolAddr, err)
	}

	return &PoolState{
		Address: poolAddress, PoolType: PoolTypeV2,
		Token0: strings.ToLower(token0), Token1: strings.ToLower(token1), Pool: simulator,
	}, nil
}

func (f *PoolStateFetcher) fetchSlipStreamPoolState(ctx context.Context, poolAddr string) (*PoolState, error) {
	token0, token1, err := f.fetchTokenAddresses(ctx, poolAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch token addresses for SlipStream pool %s: %w", poolAddr, err)
	}
	decimals0, err := f.fetchTokenDecimals(ctx, token0)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch decimals for token0 %s of SlipStream pool %s: %w", token0, poolAddr, err)
	}
	decimals1, err := f.fetchTokenDecimals(ctx, token1)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch decimals for token1 %s of SlipStream pool %s: %w", token1, poolAddr, err)
	}

	poolAddress := strings.ToLower(poolAddr)
	entityPool := entity.Pool{
		Address: poolAddress, Exchange: "aerodrome-slipstream", Type: "slipstream",
		Tokens: []*entity.PoolToken{
			{Address: strings.ToLower(token0), Decimals: decimals0, Swappable: true},
			{Address: strings.ToLower(token1), Decimals: decimals1, Swappable: true},
		},
		Reserves: entity.PoolReserves{"0", "0"},
	}

	ethrpcClient := ethrpc.NewWithClient(f.rpcClient.Client()).
		SetMulticallContract(common.HexToAddress(MulticallV3Address))
	tracker := slipstream.NewPoolTracker(&slipstream.Config{DexID: "aerodrome-slipstream"}, ethrpcClient, nil)

	rpcData, err := tracker.FetchRPCData(ctx, &entityPool, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch SlipStream RPC data for pool %s: %w", poolAddr, err)
	}

	tickSpacingVal := rpcData.TickSpacing.Int64()
	if tickSpacingVal == 0 {
		return nil, fmt.Errorf("invalid tick spacing (0) for SlipStream pool %s", poolAddr)
	}

	currentTick := int(rpcData.Slot0.Tick.Int64())
	ticks, err := f.fetchSlipStreamTicksViaMulticall(ctx, ethrpcClient, poolAddr, int(tickSpacingVal), currentTick)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch ticks for SlipStream pool %s: %w", poolAddr, err)
	}

	extra, err := json.Marshal(slipStreamExtra{
		Liquidity: rpcData.Liquidity, SqrtPriceX96: rpcData.Slot0.SqrtPriceX96,
		TickSpacing: rpcData.TickSpacing.Uint64(), FeeTier: rpcData.FeeTier.Uint64(),
		Tick: rpcData.Slot0.Tick, Ticks: ticks,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal SlipStream extra for pool %s: %w", poolAddr, err)
	}

	entityPool.Extra = string(extra)
	entityPool.Reserves = entity.PoolReserves{rpcData.Reserve0.String(), rpcData.Reserve1.String()}

	simulator, err := slipstream.NewPoolSimulator(entityPool, BaseChainID)
	if err != nil {
		return nil, fmt.Errorf("failed to create SlipStream pool simulator for %s: %w", poolAddr, err)
	}

	return &PoolState{
		Address: poolAddress, PoolType: PoolTypeSlipStream,
		Token0: strings.ToLower(token0), Token1: strings.ToLower(token1),
		TickSpacing: tickSpacingVal,
		Pool:        simulator,
	}, nil
}

func (f *PoolStateFetcher) fetchTokenAddresses(ctx context.Context, poolAddr string) (string, string, error) {
	addr := common.HexToAddress(poolAddr)
	client := f.rpcClient.Client()

	token0Data, err := client.CallContract(ctx, ethereum.CallMsg{To: &addr, Data: selectorToken0}, nil)
	if err != nil {
		return "", "", fmt.Errorf("failed to call token0() on %s: %w", poolAddr, err)
	}
	if len(token0Data) < 32 {
		return "", "", fmt.Errorf("invalid token0() response from %s: expected 32 bytes, got %d", poolAddr, len(token0Data))
	}
	token0 := common.BytesToAddress(token0Data[12:32]).Hex()

	token1Data, err := client.CallContract(ctx, ethereum.CallMsg{To: &addr, Data: selectorToken1}, nil)
	if err != nil {
		return "", "", fmt.Errorf("failed to call token1() on %s: %w", poolAddr, err)
	}
	if len(token1Data) < 32 {
		return "", "", fmt.Errorf("invalid token1() response from %s: expected 32 bytes, got %d", poolAddr, len(token1Data))
	}
	token1 := common.BytesToAddress(token1Data[12:32]).Hex()

	return token0, token1, nil
}

func (f *PoolStateFetcher) fetchStableFlag(ctx context.Context, poolAddr string) (bool, error) {
	addr := common.HexToAddress(poolAddr)
	data, err := f.rpcClient.Client().CallContract(ctx, ethereum.CallMsg{To: &addr, Data: selectorStable}, nil)
	if err != nil {
		return false, fmt.Errorf("failed to call stable() on %s: %w", poolAddr, err)
	}
	if len(data) < 32 {
		return false, fmt.Errorf("invalid stable() response from %s: expected 32 bytes, got %d", poolAddr, len(data))
	}
	return data[31] != 0, nil
}

func (f *PoolStateFetcher) fetchTokenDecimals(ctx context.Context, tokenAddr string) (uint8, error) {
	addr := common.HexToAddress(tokenAddr)
	data, err := f.rpcClient.Client().CallContract(ctx, ethereum.CallMsg{To: &addr, Data: selectorDecimals}, nil)
	if err != nil {
		return 0, fmt.Errorf("failed to call decimals() on %s: %w", tokenAddr, err)
	}
	if len(data) < 32 {
		return 0, fmt.Errorf("invalid decimals() response from %s: expected 32 bytes, got %d", tokenAddr, len(data))
	}
	return uint8(data[31]), nil
}

func (f *PoolStateFetcher) fetchSlipStreamTicks(ctx context.Context, poolAddr string, tickSpacing, currentTick int) ([]slipStreamTick, error) {
	compressedTick := currentTick / tickSpacing
	if currentTick < 0 && currentTick%tickSpacing != 0 {
		compressedTick--
	}
	currentWordPos := int16(compressedTick >> 8)

	addr := common.HexToAddress(poolAddr)
	client := f.rpcClient.Client()

	int16Type, _ := abi.NewType("int16", "", nil)
	uint256Type, _ := abi.NewType("uint256", "", nil)
	tickBitmapArgs := abi.Arguments{{Type: int16Type}}
	tickBitmapReturn := abi.Arguments{{Type: uint256Type}}

	var initializedTicks []int
	startWord := int16(max(int(currentWordPos)-tickBitmapWordRange, -32768))
	endWord := int16(min(int(currentWordPos)+tickBitmapWordRange, 32767))

	for wordPos := startWord; wordPos <= endWord; wordPos++ {
		inputData, err := tickBitmapArgs.Pack(wordPos)
		if err != nil {
			return nil, fmt.Errorf("failed to pack tickBitmap args for word %d: %w", wordPos, err)
		}
		callData := make([]byte, len(selectorTickBitmap)+len(inputData))
		copy(callData, selectorTickBitmap)
		copy(callData[len(selectorTickBitmap):], inputData)

		result, err := client.CallContract(ctx, ethereum.CallMsg{To: &addr, Data: callData}, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to call tickBitmap(%d) on pool %s: %w", wordPos, poolAddr, err)
		}
		decoded, err := tickBitmapReturn.Unpack(result)
		if err != nil {
			return nil, fmt.Errorf("failed to decode tickBitmap(%d) result for pool %s: %w", wordPos, poolAddr, err)
		}
		bitmap := decoded[0].(*big.Int)
		if bitmap.Sign() == 0 {
			continue
		}
		for bitPos := 0; bitPos < 256; bitPos++ {
			if bitmap.Bit(bitPos) == 1 {
				tickIdx := (int(wordPos)*256 + bitPos) * tickSpacing
				initializedTicks = append(initializedTicks, tickIdx)
			}
		}
		if len(initializedTicks) > 10000 {
			break
		}
	}

	if len(initializedTicks) == 0 {
		return nil, fmt.Errorf("no initialized ticks found for SlipStream pool %s", poolAddr)
	}

	int24Type, _ := abi.NewType("int24", "", nil)
	tickArgs := abi.Arguments{{Type: int24Type}}
	ticks := make([]slipStreamTick, 0, len(initializedTicks))

	for _, tickIdx := range initializedTicks {
		inputData, err := tickArgs.Pack(big.NewInt(int64(tickIdx)))
		if err != nil {
			return nil, fmt.Errorf("failed to pack ticks args for tick %d: %w", tickIdx, err)
		}
		callData := make([]byte, len(selectorTicks)+len(inputData))
		copy(callData, selectorTicks)
		copy(callData[len(selectorTicks):], inputData)

		result, err := client.CallContract(ctx, ethereum.CallMsg{To: &addr, Data: callData}, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to call ticks(%d) on pool %s: %w", tickIdx, poolAddr, err)
		}
		if len(result) < 64 {
			return nil, fmt.Errorf("invalid ticks(%d) response from pool %s: expected >=64 bytes, got %d", tickIdx, poolAddr, len(result))
		}

		liquidityGross := new(big.Int).SetBytes(result[0:32])
		liquidityNet := new(big.Int).SetBytes(result[32:64])
		if result[32] > 0x7f {
			liquidityNet.Sub(liquidityNet, new(big.Int).Lsh(big.NewInt(1), 256))
		}
		if liquidityGross.Sign() == 0 {
			continue
		}
		ticks = append(ticks, slipStreamTick{Index: tickIdx, LiquidityGross: liquidityGross, LiquidityNet: liquidityNet})
	}

	if len(ticks) == 0 {
		return nil, fmt.Errorf("no initialized ticks with liquidity found for SlipStream pool %s", poolAddr)
	}
	return ticks, nil
}

func (f *PoolStateFetcher) fetchSlipStreamTicksViaMulticall(ctx context.Context, ethrpcClient *ethrpc.Client, poolAddr string, tickSpacing, currentTick int) ([]slipStreamTick, error) {
	compressedTick := currentTick / tickSpacing
	if currentTick < 0 && currentTick%tickSpacing != 0 {
		compressedTick--
	}
	currentWordPos := int16(compressedTick >> 8)

	startWord := int16(max(int(currentWordPos)-tickBitmapWordRange, -32768))
	endWord := int16(min(int(currentWordPos)+tickBitmapWordRange, 32767))

	poolABI, err := abi.JSON(strings.NewReader(slipStreamPoolABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse SlipStream pool ABI: %w", err)
	}

	wordCount := int(endWord-startWord) + 1
	bitmapResults := make([]*big.Int, wordCount)
	wordPositions := make([]int16, wordCount)

	const batchSize = 100
	for batchStart := 0; batchStart < wordCount; batchStart += batchSize {
		batchEnd := batchStart + batchSize
		if batchEnd > wordCount {
			batchEnd = wordCount
		}

		req := ethrpcClient.NewRequest().SetContext(ctx)
		for i := batchStart; i < batchEnd; i++ {
			wp := startWord + int16(i)
			wordPositions[i] = wp
			bitmapResults[i] = new(big.Int)
			req.AddCall(&ethrpc.Call{
				ABI:    poolABI,
				Target: poolAddr,
				Method: "tickBitmap",
				Params: []any{wp},
			}, []any{&bitmapResults[i]})
		}

		if _, err := req.TryAggregate(); err != nil {
			return nil, fmt.Errorf("failed to fetch tickBitmap batch for pool %s: %w", poolAddr, err)
		}
	}

	var initializedTicks []int
	for i := 0; i < wordCount; i++ {
		bitmap := bitmapResults[i]
		if bitmap == nil || bitmap.Sign() == 0 {
			continue
		}
		for bitPos := 0; bitPos < 256; bitPos++ {
			if bitmap.Bit(bitPos) == 1 {
				tickIdx := (int(wordPositions[i])*256 + bitPos) * tickSpacing
				initializedTicks = append(initializedTicks, tickIdx)
			}
		}
	}

	if len(initializedTicks) == 0 {
		return nil, fmt.Errorf("no initialized ticks found for SlipStream pool %s", poolAddr)
	}

	type tickResult struct {
		LiquidityGross                 *big.Int
		LiquidityNet                   *big.Int
		StakedLiquidityNet             *big.Int
		FeeGrowthOutside0X128          *big.Int
		FeeGrowthOutside1X128          *big.Int
		RewardGrowthOutsideX128        *big.Int
		TickCumulativeOutside          *big.Int
		SecondsPerLiquidityOutsideX128 *big.Int
		SecondsOutside                 uint32
		Initialized                    bool
	}
	tickResults := make([]tickResult, len(initializedTicks))

	for batchStart := 0; batchStart < len(initializedTicks); batchStart += batchSize {
		batchEnd := batchStart + batchSize
		if batchEnd > len(initializedTicks) {
			batchEnd = len(initializedTicks)
		}

		req := ethrpcClient.NewRequest().SetContext(ctx)
		for i := batchStart; i < batchEnd; i++ {
			req.AddCall(&ethrpc.Call{
				ABI:    poolABI,
				Target: poolAddr,
				Method: "ticks",
				Params: []any{big.NewInt(int64(initializedTicks[i]))},
			}, []any{&tickResults[i]})
		}

		if _, err := req.TryAggregate(); err != nil {
			return nil, fmt.Errorf("failed to fetch ticks batch for pool %s: %w", poolAddr, err)
		}
	}

	ticks := make([]slipStreamTick, 0, len(initializedTicks))
	for i, tickIdx := range initializedTicks {
		tr := tickResults[i]
		if tr.LiquidityGross == nil || tr.LiquidityGross.Sign() == 0 {
			continue
		}
		liquidityNet := tr.LiquidityNet
		if liquidityNet == nil {
			liquidityNet = big.NewInt(0)
		}
		ticks = append(ticks, slipStreamTick{Index: tickIdx, LiquidityGross: tr.LiquidityGross, LiquidityNet: liquidityNet})
	}

	if len(ticks) == 0 {
		return nil, fmt.Errorf("no initialized ticks with liquidity found for SlipStream pool %s", poolAddr)
	}
	return ticks, nil
}

// slipStreamPoolABI is a minimal ABI for the Aerodrome SlipStream pool contract,
// containing only the tickBitmap and ticks functions needed for tick discovery.
const slipStreamPoolABI = `[{"inputs":[{"internalType":"int16","name":"","type":"int16"}],"name":"tickBitmap","outputs":[{"internalType":"uint256","name":"","type":"uint256"}],"stateMutability":"view","type":"function"},{"inputs":[{"internalType":"int24","name":"","type":"int24"}],"name":"ticks","outputs":[{"internalType":"uint128","name":"liquidityGross","type":"uint128"},{"internalType":"int128","name":"liquidityNet","type":"int128"},{"internalType":"int128","name":"stakedLiquidityNet","type":"int128"},{"internalType":"uint256","name":"feeGrowthOutside0X128","type":"uint256"},{"internalType":"uint256","name":"feeGrowthOutside1X128","type":"uint256"},{"internalType":"uint256","name":"rewardGrowthOutsideX128","type":"uint256"},{"internalType":"int56","name":"tickCumulativeOutside","type":"int56"},{"internalType":"uint160","name":"secondsPerLiquidityOutsideX128","type":"uint160"},{"internalType":"uint32","name":"secondsOutside","type":"uint32"},{"internalType":"bool","name":"initialized","type":"bool"}],"stateMutability":"view","type":"function"}]`
