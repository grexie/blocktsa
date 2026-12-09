package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"time"

	bolt "go.etcd.io/bbolt"
)

type receiptCost struct {
	Transaction string    `json:"transaction"`
	Timestamp   time.Time `json:"timestamp"`
	Wei         string    `json:"costWei"`
	ETH         string    `json:"costEth,omitempty"`
	Kind        string    `json:"kind,omitempty"`
	Finalized   bool      `json:"finalized"`
}
type includedCost struct {
	receiptCost
	BlockHash string `json:"blockHash"`
}

// Settled spend and estimated reservations remain separate for budget admission.
// These additional totals cover the interval between a canonical receipt and finality.
func updatePeriodCosts(b *bolt.Bucket, prefix string, stamp time.Time, delta *big.Int) error {
	for _, layout := range []string{"2006-01-02", "2006-01", "2006"} {
		if err := changeAmount(b, prefix+stamp.UTC().Format(layout), delta); err != nil {
			return err
		}
	}
	return nil
}
func setIncludedCost(t *bolt.Tx, j *Job, id uint64, next *includedCost) error {
	if j.IncludedFee == nil && next == nil {
		return nil
	}
	if j.IncludedFee != nil && next != nil && *j.IncludedFee == *next {
		return nil
	}
	index := bucket(t, "included-fees")
	for _, fee := range []*includedCost{j.IncludedFee, next} {
		if fee == nil {
			continue
		}
		value, ok := new(big.Int).SetString(fee.Wei, 10)
		if !ok || value.Sign() < 0 {
			return errors.New("invalid included fee")
		}
		key := pair(uint64(fee.Timestamp.Unix()), id)
		if fee == j.IncludedFee {
			value.Neg(value)
			if err := index.Delete(key); err != nil {
				return err
			}
		} else if err := putJSON(index, key, fee.receiptCost); err != nil {
			return err
		}
		if err := updatePeriodCosts(bucket(t, "costs"), "included:", fee.Timestamp, value); err != nil {
			return err
		}
	}
	j.IncludedFee = next
	return nil
}

func recentFees(t *bolt.Tx, deployment *receiptCost) ([]receiptCost, error) {
	const limit = 12
	rows := make([]receiptCost, 0, 44)
	if deployment != nil {
		rows = append(rows, *deployment)
	}
	for _, table := range []string{"recent", "included-fees"} {
		cur := bucket(t, table).Cursor()
		k, data := cur.Last()
		for n := 0; k != nil; n++ {
			// Finalized records are a bounded 32-row ring ordered by observation.
			if table == "included-fees" && n >= limit {
				break
			}
			var fee receiptCost
			if err := json.Unmarshal(data, &fee); err != nil {
				return nil, err
			}
			fee.Finalized = table == "recent"
			fee.Kind = "anchor"
			rows = append(rows, fee)
			k, data = cur.Prev()
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Timestamp.Equal(rows[j].Timestamp) {
			return rows[i].Transaction > rows[j].Transaction
		}
		return rows[i].Timestamp.After(rows[j].Timestamp)
	})
	rows = rows[:min(limit, len(rows))]
	for i := range rows {
		wei, ok := new(big.Int).SetString(rows[i].Wei, 10)
		if !ok || wei.Sign() < 0 {
			return nil, errors.New("invalid recorded fee")
		}
		rows[i].ETH = displayETH(wei)
	}
	return rows, nil
}

// Round once to the nearest gwei, then express the result as ETH with nine places.
func displayETH(wei *big.Int) string {
	billion := big.NewInt(1_000_000_000)
	rounded := new(big.Int).Add(wei, big.NewInt(500_000_000))
	rounded.Quo(rounded, billion)
	whole, frac := new(big.Int), new(big.Int)
	whole.QuoRem(rounded, billion, frac)
	return fmt.Sprintf("%s.%09d", whole.String(), frac.Int64())
}
