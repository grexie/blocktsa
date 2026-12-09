package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	bolt "go.etcd.io/bbolt"
)

const deploymentFeeKey = "deployment-fee"

func storedDeployment(t *bolt.Tx) (*receiptCost, error) {
	data := bucket(t, "settings").Get([]byte(deploymentFeeKey))
	if data == nil {
		return nil, nil
	}
	var fee receiptCost
	if err := json.Unmarshal(data, &fee); err != nil {
		return nil, err
	}
	return &fee, nil
}

// Fetch the specified creation receipt without signing or rebroadcasting a transaction.
func (ch *Chain) deploymentCost(ctx context.Context, c *ethclient.Client) (*receiptCost, error) {
	addr, err := contractAddr(ch.cfg)
	if err != nil {
		return nil, err
	}
	hash := common.HexToHash(ch.cfg.DeploymentTx)
	ev, tx, err := canonicalReceipt(ctx, c, hash)
	if errors.Is(err, ethereum.NotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if tx.To() != nil || !bytes.Equal(tx.Data(), artifact("deploy")) || ev.Receipt.Status != 1 || ev.Receipt.ContractAddress != addr {
		return nil, errors.New("deployment receipt differs from configured BlockTSA contract")
	}
	if err = checkCode(ctx, c, addr, ev.Receipt.BlockNumber); err != nil {
		return nil, err
	}
	cost, err := observedCost(ctx, c, ev.Receipt)
	if err != nil {
		return nil, err
	}
	return &receiptCost{Transaction: hash.Hex(), Timestamp: time.Unix(int64(ev.Header.Time), 0).UTC(), Wei: cost.String(), Kind: "deployment", Finalized: ev.State == "finalized"}, nil
}
func (ch *Chain) trackDeployment(ctx context.Context, s *Store) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		var old *receiptCost
		err := s.db.View(func(t *bolt.Tx) error { var e error; old, e = storedDeployment(t); return e })
		if err == nil && old != nil && old.Transaction == ch.cfg.DeploymentTx && old.Finalized {
			return
		}
		if err == nil {
			err = ch.with(ctx, func(ctx context.Context, c *ethclient.Client) error {
				next, e := ch.deploymentCost(ctx, c)
				if e != nil {
					return e
				}
				if old == nil && next == nil || old != nil && next != nil && *old == *next {
					return nil
				}
				return s.updateManifest(func(t *bolt.Tx) error {
					b := bucket(t, "settings")
					if next == nil {
						return b.Delete([]byte(deploymentFeeKey))
					}
					return putJSON(b, []byte(deploymentFeeKey), next)
				})
			})
		}
		if err != nil && ctx.Err() == nil {
			fmt.Println("deployment fee reconciliation will retry")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
