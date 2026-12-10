package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/keystore"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
)

//go:embed contract/*
var contractFiles embed.FS
var eventTopic = crypto.Keccak256Hash([]byte("Timestamp(bytes32,bytes32)"))

func artifact(name string) []byte {
	raw, e := contractFiles.ReadFile("contract/" + name + ".hex")
	if e != nil {
		panic(e)
	}
	b, e := hex.DecodeString(strings.TrimSpace(string(raw)))
	if e != nil {
		panic(e)
	}
	return b
}
func stampData(d []byte) []byte {
	return append(bytes.Clone(crypto.Keccak256([]byte("stamp(bytes32,bytes32)"))[:4]), d...)
}
func password(c Config) (string, error) {
	if c.PasswordFile == "" {
		return "", errors.New("set --password-file to the private keystore password file")
	}
	b, e := os.ReadFile(c.PasswordFile)
	if e != nil {
		return "", e
	}
	p := strings.TrimRight(string(b), "\r\n")
	if p == "" {
		return "", errors.New("empty password")
	}
	return p, nil
}
func wallet(c Config) (*ecdsa.PrivateKey, error) {
	if v := os.Getenv("BLOCKTSA_PRIVATE_KEY"); v != "" {
		k, e := crypto.HexToECDSA(strings.TrimPrefix(v, "0x"))
		if e != nil {
			return nil, errors.New("invalid external signing secret")
		}
		return k, nil
	}
	ks := keystore.NewKeyStore(c.Wallet, keystore.StandardScryptN, keystore.StandardScryptP)
	a := ks.Accounts()
	if len(a) != 1 {
		return nil, errors.New("keystore must contain exactly one account")
	}
	p, e := password(c)
	if e != nil {
		return nil, e
	}
	b, e := os.ReadFile(a[0].URL.Path)
	if e != nil {
		return nil, e
	}
	k, e := keystore.DecryptKey(b, p)
	if e != nil {
		return nil, e
	}
	return k.PrivateKey, nil
}

type Chain struct {
	cfg     Config
	key     *ecdsa.PrivateKey
	address common.Address
	offset  int
}

func (ch *Chain) with(ctx context.Context, fn func(context.Context, *ethclient.Client) error) error {
	urls := strings.Split(ch.cfg.RPC, ",")
	var last error
	for i := range urls {
		idx := (ch.offset + i) % len(urls)
		try, cancel := context.WithTimeout(ctx, 18*time.Second)
		url := strings.TrimSpace(urls[idx])
		if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
			cancel()
			return errors.New("HTTP(S) RPC required")
		}
		c, e := ethclient.DialContext(try, url)
		if e == nil {
			var id *big.Int
			id, e = c.ChainID(try)
			if e == nil && id.Cmp(big.NewInt(ch.cfg.ChainID)) != 0 {
				e = errors.New("RPC chain ID mismatch")
			}
			if e == nil {
				e = fn(try, c)
			}
			c.Close()
		}
		cancel()
		if e == nil {
			ch.offset = idx
			return nil
		}
		last = e
		if ctx.Err() != nil {
			break
		}
	}
	return last
}
func contractAddr(c Config) (common.Address, error) {
	if !common.IsHexAddress(c.Contract) || common.HexToAddress(c.Contract) == (common.Address{}) {
		return common.Address{}, errors.New("configure the deployed --contract address")
	}
	return common.HexToAddress(c.Contract), nil
}
func checkCode(ctx context.Context, c *ethclient.Client, addr common.Address, n *big.Int) error {
	b, e := c.CodeAt(ctx, addr, n)
	if e != nil {
		return e
	}
	if !bytes.Equal(b, artifact("runtime")) {
		return errors.New("unexpected contract runtime")
	}
	return nil
}
func (ch *Chain) sign(ctx context.Context, c *ethclient.Client, nonce uint64, to *common.Address, data []byte, previous *types.Transaction) (*types.Transaction, error) {
	head, e := c.HeaderByNumber(ctx, nil)
	if e != nil {
		return nil, e
	}
	gas, e := c.EstimateGas(ctx, ethereum.CallMsg{From: ch.address, To: to, Data: data})
	if e != nil {
		return nil, e
	}
	var tx *types.Transaction
	bump := func(v *big.Int) *big.Int {
		return new(big.Int).Add(new(big.Int).Div(new(big.Int).Mul(v, big.NewInt(9)), big.NewInt(8)), big.NewInt(1))
	}
	if head.BaseFee != nil {
		tip, e := c.SuggestGasTipCap(ctx)
		if e != nil {
			return nil, e
		}
		fee := new(big.Int).Add(new(big.Int).Mul(head.BaseFee, big.NewInt(2)), tip)
		if previous != nil {
			tip = maxBig(tip, bump(previous.GasTipCap()))
			fee = maxBig(fee, bump(previous.GasFeeCap()))
		}
		tx = types.NewTx(&types.DynamicFeeTx{ChainID: big.NewInt(ch.cfg.ChainID), Nonce: nonce, GasTipCap: tip, GasFeeCap: fee, Gas: gas, To: to, Data: data})
	} else {
		price, e := c.SuggestGasPrice(ctx)
		if e != nil {
			return nil, e
		}
		if previous != nil {
			price = maxBig(price, bump(previous.GasPrice()))
		}
		tx = types.NewTx(&types.LegacyTx{Nonce: nonce, GasPrice: price, Gas: gas, To: to, Data: data})
	}
	exposure := new(big.Int).Mul(tx.GasFeeCap(), new(big.Int).SetUint64(gas))
	exposure.Add(exposure, big.NewInt(ch.cfg.ExtraFee))
	if exposure.Cmp(big.NewInt(ch.cfg.MaxFee)) > 0 {
		return nil, errors.New("per-transaction budget exceeded")
	}
	bal, e := c.BalanceAt(ctx, ch.address, nil)
	if e != nil {
		return nil, e
	}
	if bal.Cmp(exposure) < 0 {
		return nil, errors.New("insufficient funds")
	}
	return types.SignTx(tx, types.LatestSignerForChainID(big.NewInt(ch.cfg.ChainID)), ch.key)
}
func maxBig(a, b *big.Int) *big.Int {
	if a.Cmp(b) >= 0 {
		return a
	}
	return b
}

type Evidence struct {
	State   string
	Header  *types.Header
	Log     *types.Log
	Receipt *types.Receipt
}

func canonicalReceipt(ctx context.Context, c *ethclient.Client, tx common.Hash) (Evidence, *types.Transaction, error) {
	var ev Evidence
	r, e := c.TransactionReceipt(ctx, tx)
	if e != nil {
		return ev, nil, e
	}
	if r.TxHash != tx || r.BlockNumber == nil {
		return ev, nil, errors.New("receipt identity mismatch")
	}
	h, e := c.HeaderByNumber(ctx, r.BlockNumber)
	if e != nil {
		return ev, nil, e
	}
	if h.Hash() != r.BlockHash {
		return ev, nil, ethereum.NotFound
	}
	member, e := c.TransactionInBlock(ctx, r.BlockHash, r.TransactionIndex)
	if e != nil {
		return ev, nil, e
	}
	if member.Hash() != tx {
		return ev, nil, errors.New("transaction absent from canonical block")
	}
	ev = Evidence{State: "included", Header: h, Receipt: r}

	for _, level := range []struct {
		tag   rpc.BlockNumber
		state string
	}{{rpc.FinalizedBlockNumber, "finalized"}, {rpc.SafeBlockNumber, "safe"}} {
		tag, e := c.HeaderByNumber(ctx, big.NewInt(int64(level.tag)))
		if e == nil && tag.Number.Cmp(h.Number) >= 0 {
			again, e := c.HeaderByNumber(ctx, h.Number)
			if e != nil {
				return ev, nil, e
			}
			if again.Hash() != h.Hash() {
				return ev, nil, ethereum.NotFound
			}
			ev.State = level.state
			break
		}
	}
	return ev, member, nil
}
func inspect(ctx context.Context, c *ethclient.Client, addr common.Address, d []byte, tx common.Hash, logIndex *uint) (Evidence, error) {
	if len(d) != 64 {
		return Evidence{}, errors.New("expected a 64-byte Merkle root")
	}
	ev, _, e := canonicalReceipt(ctx, c, tx)
	if e != nil {
		return ev, e
	}
	if ev.Receipt.Status == 1 {
		if e = checkCode(ctx, c, addr, ev.Receipt.BlockNumber); e != nil {
			return ev, e
		}
		for _, l := range ev.Receipt.Logs {
			if l != nil && (logIndex == nil || l.Index == *logIndex) && !l.Removed && l.BlockNumber == ev.Header.Number.Uint64() && l.TxIndex == ev.Receipt.TransactionIndex && l.Address == addr && l.TxHash == tx && l.BlockHash == ev.Receipt.BlockHash && len(l.Data) == 0 && len(l.Topics) == 3 && l.Topics[0] == eventTopic && bytes.Equal(l.Topics[1][:], d[:32]) && bytes.Equal(l.Topics[2][:], d[32:]) {
				ev.Log = l
				break
			}
		}
		if ev.Log == nil {
			return ev, errors.New("matching commitment event absent")
		}
	}
	return ev, nil
}

func observedCost(ctx context.Context, c *ethclient.Client, r *types.Receipt) (*big.Int, error) {
	if r.EffectiveGasPrice == nil {
		return nil, errors.New("receipt lacks effective gas price")
	}
	cost := new(big.Int).Mul(new(big.Int).SetUint64(r.GasUsed), r.EffectiveGasPrice)
	var extra struct {
		L1Fee, OperatorFee, OperatorFeeScalar, OperatorFeeConstant *hexutil.Big
		BlockHash                                                  common.Hash
	}
	if e := c.Client().CallContext(ctx, &extra, "eth_getTransactionReceipt", r.TxHash); e != nil {
		return nil, e
	}
	if extra.BlockHash != r.BlockHash {
		return nil, errors.New("receipt changed during accounting")
	}
	if extra.L1Fee != nil {
		cost.Add(cost, extra.L1Fee.ToInt())
	}
	if extra.OperatorFee != nil {
		cost.Add(cost, extra.OperatorFee.ToInt())
	} else if extra.OperatorFeeScalar != nil || extra.OperatorFeeConstant != nil {
		// Query the formula active at inclusion. OP Stack changed the scalar multiplier at Jovian.
		oracle := common.HexToAddress("0x420000000000000000000000000000000000000F")
		data := append(crypto.Keccak256([]byte("getOperatorFee(uint256)"))[:4], common.LeftPadBytes(new(big.Int).SetUint64(r.GasUsed).Bytes(), 32)...)
		fee, e := c.CallContractAtHash(ctx, ethereum.CallMsg{To: &oracle, Data: data}, r.BlockHash)
		if e != nil {
			return nil, e
		}
		if len(fee) != 32 {
			return nil, errors.New("operator fee oracle returned invalid amount")
		}
		cost.Add(cost, new(big.Int).SetBytes(fee))
	}
	return cost, nil
}
func (ch *Chain) deploy(ctx context.Context) (common.Address, error) {
	var addr common.Address
	var signed *types.Transaction
	e := ch.with(ctx, func(ctx context.Context, c *ethclient.Client) error {
		if signed == nil {
			n, e := c.PendingNonceAt(ctx, ch.address)
			if e != nil {
				return e
			}
			signed, e = ch.sign(ctx, c, n, nil, artifact("deploy"), nil)
			if e != nil {
				return e
			}
			addr = crypto.CreateAddress(ch.address, n)
		}
		e := c.SendTransaction(ctx, signed)
		if e != nil && !strings.Contains(e.Error(), "already known") {
			return e
		}
		return nil
	})
	if e != nil {
		return addr, e
	}
	fmt.Printf("transaction %s\n", signed.Hash())
	for {
		e = ch.with(ctx, func(ctx context.Context, c *ethclient.Client) error {
			r, e := c.TransactionReceipt(ctx, signed.Hash())
			if e != nil {
				return e
			}
			if r.Status != 1 || r.ContractAddress != addr {
				return errors.New("deployment receipt mismatch")
			}
			return checkCode(ctx, c, addr, r.BlockNumber)
		})
		if e == nil {
			return addr, nil
		}
		select {
		case <-ctx.Done():
			return addr, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
