# DEX Swap Simulator

A Go CLI tool that validates the accuracy of [kyberswap-dex-lib](https://github.com/KyberNetwork/kyberswap-dex-lib) pool simulation against real on-chain data for **Aerodrome DEX** pools on **Base network**.

It fetches pool state via RPC, runs the kyberswap-dex-lib `CalcAmountOut` simulation, queries the on-chain contract for the same swap, and compares results — reporting deviation metrics.

## How It Works

```
┌─────────────┐     ┌──────────────────┐     ┌─────────────────┐
│  Load Config │────▶│  Connect to RPC  │────▶│  Health Check   │
│  (env + CLI) │     │  (Base network)  │     │  (block number) │
└─────────────┘     └──────────────────┘     └────────┬────────┘
                                                       │
                                              For each pool:
                                                       ▼
                                             ┌─────────────────┐
                                             │  Detect Pool    │
                                             │  Type (V2 or    │
                                             │  SlipStream)    │
                                             └────────┬────────┘
                                                       │
                                    ┌──────────────────┼──────────────────┐
                                    ▼                                     ▼
                          ┌─────────────────┐                   ┌─────────────────┐
                          │  Fetch State    │                   │  Fetch State    │
                          │  (V2: reserves, │                   │  (SlipStream:   │
                          │   stable flag)  │                   │   ticks, sqrtP) │
                          └────────┬────────┘                   └────────┬────────┘
                                    └──────────────────┬──────────────────┘
                                                       ▼
                                    ┌──────────────────┼──────────────────┐
                                    ▼                                     ▼
                          ┌─────────────────┐                   ┌─────────────────┐
                          │  Simulate       │                   │  Query On-Chain │
                          │  (CalcAmountOut │                   │  (getAmountOut  │
                          │   off-chain)    │                   │   or quoter)    │
                          └────────┬────────┘                   └────────┬────────┘
                                    └──────────────────┬──────────────────┘
                                                       ▼
                                             ┌─────────────────┐
                                             │  Compare &      │
                                             │  Report         │
                                             │  (deviation %)  │
                                             └─────────────────┘
```

### Pipeline Steps

1. **Config & Connect** — Reads `RPC_URL` from environment, pool addresses and swap params from CLI flags (defaults to 3 known WETH/USDC Aerodrome pools). Connects to Base RPC and verifies connectivity via block number query.

2. **Detect Pool Type** — Probes each pool contract: a successful `stable()` call means V2, a successful `tickSpacing()` call means SlipStream (concentrated liquidity).

3. **Fetch Pool State** — Retrieves on-chain state using kyberswap-dex-lib pool trackers:
   - **V2**: token addresses, decimals, reserves, stable/volatile flag
   - **SlipStream**: token addresses, decimals, slot0 (sqrtPriceX96, tick, liquidity), fee tier, and all initialized ticks via tickBitmap multicall scanning

4. **Simulate Off-Chain** — Calls `CalcAmountOut` on the kyberswap-dex-lib pool simulator to compute expected swap output without touching the chain.

5. **Query On-Chain** — Calls the actual contract for ground-truth:
   - **V2**: `pool.getAmountOut(amountIn, tokenIn)`
   - **SlipStream**: `quoter.quoteExactInputSingle(params)`

6. **Compare & Report** — Computes absolute difference, relative deviation percentage, and flags significant deviations above the configured threshold.

If any pool fails at any step, the error is recorded and the pipeline continues with remaining pools.

## Supported Pool Types

| Type           | Description                                     | On-Chain Query                             |
| -------------- | ----------------------------------------------- | ------------------------------------------ |
| **V2**         | Velodrome V2-style constant-product/stable swap | `pool.getAmountOut()`                      |
| **SlipStream** | Concentrated liquidity (Uniswap V3-style)       | Aerodrome quoter `quoteExactInputSingle()` |

## Default Pools (WETH/USDC on Base)

| Pool             | Address                                      | Type       |
| ---------------- | -------------------------------------------- | ---------- |
| SlipStream 0.05% | `0xb2cc224c1c9fee385f8ad6a55b4d94e92359dc59` | SlipStream |
| V2               | `0xcdac0d6c6c59727a65f871236188350531885c43` | V2         |
| SlipStream 0.01% | `0xdbc6998296caa1652a810dc8d3baf4a8294330f1` | SlipStream |

## Quick Start

### Prerequisites

- Go 1.21+
- A Base network RPC endpoint

### Build

```bash
go build -o simulator ./cmd/simulator/
```

### Run

```bash
# Minimal — uses default pools (WETH→USDC, 1 ETH)
RPC_URL="https://your-base-rpc-url" ./simulator

# Custom pools
RPC_URL="https://your-base-rpc-url" ./simulator \
  -pools "0xb2cc224c1c9fee385f8ad6a55b4d94e92359dc59,0xcdac0d6c6c59727a65f871236188350531885c43"

# Custom swap parameters
RPC_URL="https://your-base-rpc-url" ./simulator \
  -input-token "0x4200000000000000000000000000000000000006" \
  -output-token "0x833589fCD6eDb6E08f4c7C32D4f71b54bdA02913" \
  -input-amount "500000000000000000"

# Save JSON output to file
RPC_URL="https://your-base-rpc-url" ./simulator -output report.json
```

## Configuration

### Environment Variables

| Variable              | Required | Default | Description                    |
| --------------------- | -------- | ------- | ------------------------------ |
| `RPC_URL`             | Yes      | —       | Base network RPC endpoint      |
| `DEVIATION_THRESHOLD` | No       | `0.1`   | Deviation threshold percentage |

### CLI Flags

| Flag            | Default                       | Description                    |
| --------------- | ----------------------------- | ------------------------------ |
| `-pools`        | 3 default WETH/USDC pools     | Comma-separated pool addresses |
| `-input-token`  | WETH (`0x4200...0006`)        | Input token address            |
| `-output-token` | USDC (`0x8335...2913`)        | Output token address           |
| `-input-amount` | `1000000000000000000` (1 ETH) | Input amount in wei            |
| `-output`       | stdout                        | File path for JSON output      |

## Output

### Human-Readable (stderr)

```
=== DEX Swap Simulation Report ===
Block Number: 41874165
Timestamp:    2026-02-08T08:01:19Z
Results:      3
--------------------------------------------------

[Pool 1] 0xb2cc224c1c9fee385f8ad6a55b4d94e92359dc59 (SlipStream)
  Input Token:     0x4200000000000000000000000000000000000006
  Output Token:    0x833589fCD6eDb6E08f4c7C32D4f71b54bdA02913
  Input Amount:    1000000000000000000
  Simulated Output: 2080727120
  On-Chain Output:  2080727120
  Absolute Diff:    0
  Relative Deviation: 0.000000%
```

### JSON (stdout)

```json
{
  "block_number": 41874165,
  "timestamp": "2026-02-08T08:01:19Z",
  "results": [
    {
      "pool_address": "0xb2cc224c1c9fee385f8ad6a55b4d94e92359dc59",
      "pool_type": "SlipStream",
      "input_token": "0x4200000000000000000000000000000000000006",
      "output_token": "0x833589fCD6eDb6E08f4c7C32D4f71b54bdA02913",
      "input_amount": "1000000000000000000",
      "simulated_output": "2080727120",
      "on_chain_output": "2080727120",
      "absolute_diff": "0",
      "relative_deviation_pct": 0,
      "significant_deviation": false
    }
  ]
}
```


## Project Structure

```
├── cmd/simulator/
│   └── main.go              # CLI entry point, wires everything together
├── internal/
│   ├── config/              # Configuration loading (env vars + CLI flags)
│   ├── rpc/                 # Ethereum RPC client wrapper + health check
│   ├── fetcher/             # Pool type detection + state fetching via kyberswap-dex-lib
│   ├── simulator/           # Off-chain swap simulation (CalcAmountOut)
│   ├── querier/             # On-chain swap output queries (getAmountOut / quoter)
│   ├── reporter/            # Deviation computation, formatting, JSON serialization
│   └── orchestrator/        # Multi-pool pipeline coordination
├── go.mod
├── go.sum
└── README.md
```

## Testing

```bash
# Run all unit tests
go test ./...

# Run with verbose output
go test -v ./...
```

## Key Dependencies

- [kyberswap-dex-lib](https://github.com/KyberNetwork/kyberswap-dex-lib) — Pool simulation engine (CalcAmountOut)
- [go-ethereum](https://github.com/ethereum/go-ethereum) — Ethereum client, ABI encoding
- [ethrpc](https://github.com/KyberNetwork/ethrpc) — Multicall-enabled RPC client
