package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/keystore"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	bolt "go.etcd.io/bbolt"
)

var version = "dev"

const usage = `BlockTSA • Time passes. Proof remains.

blocktsa serve                         start the API and anchoring worker
blocktsa wallet create|address|balance manage an encrypted wallet
blocktsa deploy --chain base-sepolia   deploy the embedded contract
blocktsa submit FILE [--algorithm sha512] [--salt HEX]
blocktsa status 0xHASH
blocktsa download 0xHASH               write exact manifest to stdout
blocktsa verify FILE --manifest PATH [--proof proof.json | --tx 0xTX]
blocktsa stats | compact NEW_DB | version

Configuration: BLOCKTSA_CONFIG points to a JSON object of string options.
BLOCKTSA_* environment variables and --option flags override the file.
Use --service, --db, --rpc, --chain-id and --contract to select an instance.`

func compactInto(src *bolt.DB, dest string) (err error) {
	f, e := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	defer func() {
		if err != nil {
			os.Remove(dest)
		}
	}()
	out, e := bolt.Open(dest, 0600, nil)
	if e != nil {
		return e
	}
	err = bolt.Compact(out, src, 16<<20)
	if err == nil {
		err = out.View(func(t *bolt.Tx) error {
			var first error
			for e := range t.Check() {
				if first == nil {
					first = e
				}
			}
			return first
		})
	}
	return errors.Join(err, out.Close())
}
func fetch(ctx context.Context, c Config, method, path string, w io.Writer) error {
	req, e := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Service, "/")+path, nil)
	if e != nil {
		return e
	}
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("service returned HTTP %d", res.StatusCode)
	}
	_, e = io.Copy(w, io.LimitReader(res.Body, 16<<20))
	return e
}
func readLimited(path string, limit int64) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("file exceeds limit")
	}
	return b, e
}

type Proof struct {
	Manifest
	DocumentHash  string `json:"documentHash"`
	HashAlgorithm string `json:"hashAlgorithm"`
	Salt          string `json:"salt"`
	Hashing       string `json:"hashing"`
}

func fileCommand(ctx context.Context, c Config, args []string) error {
	if len(args) < 2 {
		return errors.New("document path required")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	alg := f.String("algorithm", "sha512", "hash algorithm")
	saltHex := f.String("salt", "", "32-byte salt in hexadecimal")
	manifest := f.String("manifest", "manifest.txt", "manifest path")
	proof := f.String("proof", "", "BlockTSA proof file or proof JSON metadata")
	tx := f.String("tx", "", "transaction hash")
	if e := f.Parse(args[2:]); e != nil {
		return e
	}
	if f.NArg() != 0 {
		return errors.New("unexpected argument")
	}
	var meta Proof
	var embedded []byte
	if *proof != "" {
		if args[0] != "verify" {
			return errors.New("proof metadata is for verification")
		}
		var e error
		meta, embedded, e = readProof(*proof)
		if e != nil {
			return e
		}
		if meta.HashAlgorithm != "" {
			*alg = meta.HashAlgorithm
		}
		if meta.Salt != "" {
			if meta.Hashing != "blocktsa-salted-v1" {
				return errors.New("unsupported salting procedure")
			}
			*saltHex = meta.Salt
		}
		if *tx == "" {
			*tx = meta.Transaction
		}
		if c.Contract == "" {
			c.Contract = meta.Contract
		}
		if meta.ChainID != c.ChainID {
			return errors.New("proof chain ID differs from configured chain")
		}
	}
	var salt []byte
	var e error
	if *saltHex != "" {
		salt, e = hex.DecodeString(strings.TrimPrefix(*saltHex, "0x"))
		if e != nil {
			return errors.New("invalid salt")
		}
	}
	doc, e := os.Open(args[1])
	if e != nil {
		return e
	}
	defer doc.Close()
	h, e := document(doc, *alg, salt)
	if e != nil {
		return e
	}
	if args[0] == "submit" {
		return fetch(ctx, c, "POST", "/submit/"+external(h), os.Stdout)
	}
	data := embedded
	if data == nil {
		data, e = readLimited(*manifest, maxManifest)
		if e != nil {
			return e
		}
	}
	d, e := checkManifest(data, h)
	if e != nil {
		return e
	}
	addr, e := contractAddr(c)
	if e != nil {
		return e
	}
	if *proof != "" && (meta.DocumentHash != "" && meta.DocumentHash != external(h) || meta.Digest != external(d) || !strings.EqualFold(meta.Contract, addr.Hex())) {
		return errors.New("local data differs from proof metadata")
	}
	ch := Chain{cfg: c}
	var ev Evidence
	e = ch.with(ctx, func(ctx context.Context, client *ethclient.Client) error {
		hash := *tx
		if hash == "" {
			logs, e := client.FilterLogs(ctx, ethereum.FilterQuery{Addresses: []common.Address{addr}, Topics: [][]common.Hash{{eventTopic}, {common.BytesToHash(d[:32])}, {common.BytesToHash(d[32:])}}})
			if e != nil {
				return errors.New("event search unavailable; specify --tx")
			}
			if len(logs) == 0 {
				return errMissing
			}
			hash = logs[len(logs)-1].TxHash.Hex()
		}
		raw, e := parseHash(hash)
		if e != nil || len(raw) != 32 {
			return errors.New("invalid transaction hash")
		}
		ev, e = inspect(ctx, client, addr, d, common.BytesToHash(raw))
		if e != nil {
			return e
		}
		if ev.Log == nil {
			return errors.New("transaction reverted")
		}
		if *proof != "" && (meta.BlockHash != ev.Header.Hash().Hex() || meta.BlockNumber != ev.Header.Number.Uint64() || meta.LogIndex == nil || *meta.LogIndex != ev.Log.Index || meta.Timestamp == nil || !meta.Timestamp.Equal(time.Unix(int64(ev.Header.Time), 0)) || !strings.EqualFold(meta.Transaction, hash)) {
			return errors.New("chain evidence differs from proof metadata")
		}
		return nil
	})
	if e != nil {
		return e
	}
	fmt.Printf("%s • %s • block %d • %s\n", ev.State, external(d), ev.Header.Number, time.Unix(int64(ev.Header.Time), 0).UTC().Format(time.RFC3339))
	if ev.State != "finalized" && !(embedded != nil && ev.State == "safe") {
		return errors.New("inclusion verified; finality pending")
	}
	return nil
}
func run(ctx context.Context, args []string) error {
	c, args, e := configuration(args)
	if e != nil {
		return e
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	switch args[0] {
	case "version":
		fmt.Println("blocktsa", version)
		return nil
	case "healthcheck":
		c.Service = "http://127.0.0.1:8080"
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return fetch(ctx, c, "GET", "/healthz", io.Discard)
	case "serve":
		return serve(ctx, c)
	case "compact":
		if len(args) != 2 {
			return errors.New("provide a new destination file")
		}
		return compact(c.DB, args[1])
	case "stats":
		return fetch(ctx, c, "GET", "/stats", os.Stdout)
	case "submit", "verify":
		return fileCommand(ctx, c, args)
	case "status", "download":
		if len(args) != 2 {
			return errors.New("provide one hash")
		}
		h, e := parseHash(args[1])
		if e != nil {
			return e
		}
		suffix := "status"
		if args[0] == "download" {
			suffix = "manifest"
		}
		return fetch(ctx, c, "GET", "/"+external(h)+"/"+suffix, os.Stdout)
	case "wallet", "deploy":
		if args[0] == "wallet" && len(args) != 2 {
			return errors.New("choose wallet create, address or balance")
		}
		if args[0] == "wallet" && args[1] == "create" {
			p, e := password(c)
			if e != nil {
				return e
			}
			ks := keystore.NewKeyStore(c.Wallet, keystore.StandardScryptN, keystore.StandardScryptP)
			if len(ks.Accounts()) != 0 {
				return errors.New("wallet already exists")
			}
			a, e := ks.NewAccount(p)
			if e == nil {
				fmt.Println(a.Address.Hex())
			}
			return e
		}
		k, e := wallet(c)
		if e != nil {
			return e
		}
		ch := Chain{cfg: c, key: k, address: crypto.PubkeyToAddress(k.PublicKey)}
		if args[0] == "deploy" {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			addr, e := ch.deploy(ctx)
			if e == nil {
				fmt.Println("contract", addr.Hex())
			}
			return e
		}
		switch args[1] {
		case "address":
			fmt.Println(ch.address.Hex())
			return nil
		case "balance":
			return ch.with(ctx, func(ctx context.Context, cl *ethclient.Client) error {
				var b *big.Int
				b, e := cl.BalanceAt(ctx, ch.address, nil)
				if e == nil {
					fmt.Println(b, "wei")
				}
				return e
			})
		}
	}
	return errors.New("unknown command; see blocktsa help")
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if e := run(ctx, os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, "blocktsa:", redactError(e))
		os.Exit(1)
	}
}
func redactError(e error) string {
	s := e.Error()
	if strings.Contains(s, "://") {
		return "network request failed; check the configured endpoint"
	}
	return s
}
