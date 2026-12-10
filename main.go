package main

import (
	"bytes"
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
blocktsa download 0xHASH [--salt HEX]  write an armored proof to stdout
blocktsa verify FILE --proof saved.txt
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

func fileCommand(ctx context.Context, c Config, args []string) error {
	if len(args) < 2 {
		return errors.New("document path required")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	var p Proof
	var algorithm, saltHex, path string
	if args[0] == "submit" {
		f.StringVar(&algorithm, "algorithm", "sha512", "hash algorithm")
		f.StringVar(&saltHex, "salt", "", "32-byte salt in hexadecimal")
	} else {
		f.StringVar(&path, "proof", "", "armored BlockTSA proof file")
	}
	if err := f.Parse(args[2:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected argument")
	}
	if args[0] == "verify" {
		if path == "" {
			return errors.New("provide --proof and an armored BlockTSA proof")
		}
		var err error
		p, err = readProof(path)
		if err != nil {
			return err
		}
		algorithm, saltHex = p.HashAlgorithm, p.Salt
	}
	var salt []byte
	if saltHex != "" {
		var err error
		salt, err = hex.DecodeString(strings.TrimPrefix(saltHex, "0x"))
		if err != nil {
			return errors.New("invalid salt")
		}
	}
	doc, err := os.Open(args[1])
	if err != nil {
		return err
	}
	defer doc.Close()
	h, err := document(doc, algorithm, salt)
	if err != nil {
		return err
	}
	if args[0] == "submit" {
		return fetch(ctx, c, "POST", "/submit/"+external(h), os.Stdout)
	}
	if p.DocumentHash != external(h) {
		return errors.New("document hash mismatch")
	}
	fmt.Fprintln(os.Stderr, "Local document hash and Merkle inclusion verified.")
	if c.Contract == "" {
		c.Contract = p.Contract
	}
	addr, err := contractAddr(c)
	if err != nil {
		return err
	}
	if p.ChainID != c.ChainID || !strings.EqualFold(p.Contract, addr.Hex()) {
		return errors.New("proof differs from configured chain or contract")
	}
	root, _ := parseHash(p.MerkleRoot)
	ch := Chain{cfg: c}
	var ev Evidence
	err = ch.with(ctx, func(ctx context.Context, client *ethclient.Client) error {
		var err error
		ev, err = inspect(ctx, client, addr, root, common.HexToHash(p.Transaction), p.LogIndex)
		if err != nil {
			return err
		}
		if ev.Log == nil {
			return errors.New("transaction reverted")
		}
		if p.BlockHash != ev.Header.Hash().Hex() || *p.BlockNumber != ev.Header.Number.Uint64() ||
			!p.Timestamp.Equal(time.Unix(int64(ev.Header.Time), 0)) {
			return errors.New("chain evidence differs from proof metadata")
		}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Printf("%s • %s • block %d • %s\n", ev.State, p.MerkleRoot, ev.Header.Number, p.Timestamp.UTC().Format(time.RFC3339))
	if ev.State == "included" {
		return errors.New("canonical inclusion verified; safety pending")
	}
	return nil
}

func downloadProof(ctx context.Context, c Config, args []string) error {
	if len(args) == 0 {
		return errors.New("provide one document hash")
	}
	h, err := parseHash(args[0])
	if err != nil {
		return err
	}
	f := flag.NewFlagSet("download", flag.ContinueOnError)
	salt := f.String("salt", "", "32-byte local private salt")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected argument")
	}
	var data bytes.Buffer
	if err := fetch(ctx, c, "GET", "/"+external(h)+"/proof", &data); err != nil {
		return err
	}
	p, err := decodeProof(data.Bytes())
	if err != nil {
		return err
	}
	if p.DocumentHash != external(h) || p.Salt != "" {
		return errors.New("unexpected proof from service")
	}
	if *salt != "" {
		p.Hashing, p.Salt = "blocktsa-salted-v1", strings.ToLower(strings.TrimPrefix(*salt, "0x"))
	}
	return writeProof(os.Stdout, p)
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
	case "download":
		return downloadProof(ctx, c, args[1:])
	case "status":
		if len(args) != 2 {
			return errors.New("provide one hash")
		}
		h, e := parseHash(args[1])
		if e != nil {
			return e
		}
		return fetch(ctx, c, "GET", "/"+external(h)+"/status", os.Stdout)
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
