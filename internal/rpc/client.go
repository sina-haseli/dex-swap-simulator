package rpc

import (
	"context"
	"fmt"

	"github.com/ethereum/go-ethereum/ethclient"
)

type RPCClient struct {
	client *ethclient.Client
}

func NewRPCClient(rpcURL string) (*RPCClient, error) {
	client, err := ethclient.Dial(rpcURL)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to RPC endpoint %q: %w", rpcURL, err)
	}
	return &RPCClient{client: client}, nil
}

func (r *RPCClient) HealthCheck(ctx context.Context) (uint64, error) {
	blockNumber, err := r.client.BlockNumber(ctx)
	if err != nil {
		return 0, fmt.Errorf("RPC health check failed: connected but unable to query block number: %w", err)
	}
	return blockNumber, nil
}

func (r *RPCClient) Client() *ethclient.Client {
	return r.client
}
