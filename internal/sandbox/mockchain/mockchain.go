// Package mockchain is a fake Solana JSON-RPC node for the sandbox. It answers the two methods the
// service uses (getSignaturesForAddress and getTransaction, jsonParsed) in the same shape as a real
// node, and lets you create transfers with POST /simulate/transfer. A transfer only becomes
// finalized after FinalityDelay, so the service's retry path runs too.
package mockchain

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/domain"
	"github.com/Pedynho/donation-live-solana/internal/platform/base58"
)

const (
	systemProgram = "11111111111111111111111111111111"
	tokenProgram  = "TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA"
	fee           = 5000
)

// Config describes the fake wallet.
type Config struct {
	Wallet           string
	USDCMint         string
	USDCTokenAccount string
	FinalityDelay    time.Duration
}

type tx struct {
	sig       string
	slot      uint64
	created   time.Time
	failed    bool
	keys      []key
	pre, post []int64
	preTok    []tokBal
	postTok   []tokBal
}

type key struct {
	Pubkey   string `json:"pubkey"`
	Signer   bool   `json:"signer"`
	Writable bool   `json:"writable"`
	Source   string `json:"source"`
}

type tokBal struct {
	AccountIndex  int    `json:"accountIndex"`
	Mint          string `json:"mint"`
	Owner         string `json:"owner"`
	ProgramID     string `json:"programId"`
	UITokenAmount struct {
		Amount   string `json:"amount"`
		Decimals int    `json:"decimals"`
	} `json:"uiTokenAmount"`
}

// Chain is the in-memory ledger.
type Chain struct {
	cfg  Config
	now  func() time.Time
	mu   sync.Mutex
	slot uint64
	txs  map[string]*tx
	log  []*tx // oldest first
}

// New makes a chain.
func New(cfg Config) *Chain {
	return &Chain{cfg: cfg, now: time.Now, slot: 300_000_000, txs: map[string]*tx{}}
}

func randomKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base58.Encode(b)
}

func randomSig() string {
	b := make([]byte, 64)
	_, _ = rand.Read(b)
	return base58.Encode(b)
}

// TransferRequest is the body of POST /simulate/transfer.
type TransferRequest struct {
	Asset     string `json:"asset"`
	Amount    string `json:"amount"`
	Reference string `json:"reference,omitempty"`
	Payer     string `json:"payer,omitempty"`
	Failed    bool   `json:"failed,omitempty"`
}

// TransferResponse says which signature was created.
type TransferResponse struct {
	Signature   string    `json:"signature"`
	FinalizedAt time.Time `json:"finalizedAt"`
}

// Transfer records a transfer to the configured wallet.
func (c *Chain) Transfer(r TransferRequest) (TransferResponse, error) {
	asset := domain.Asset(strings.ToUpper(r.Asset))
	amt, err := domain.ParseAmount(asset, r.Amount)
	if err != nil {
		return TransferResponse{}, err
	}
	if r.Reference != "" && !base58.IsPublicKey(r.Reference) {
		return TransferResponse{}, errors.New("reference must be a base58 public key")
	}
	payer := r.Payer
	if payer == "" {
		payer = randomKey()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slot += 3
	t := &tx{sig: randomSig(), slot: c.slot, created: c.now(), failed: r.Failed}
	credited := amt.Units
	if r.Failed {
		credited = 0
	}
	switch asset {
	case domain.SOL:
		t.keys = []key{{payer, true, true, "transaction"}, {c.cfg.Wallet, false, true, "transaction"}}
		t.pre = []int64{10_000_000_000, 1_000_000_000}
		t.post = []int64{10_000_000_000 - credited - fee, 1_000_000_000 + credited}
		if r.Reference != "" {
			t.keys = append(t.keys, key{r.Reference, false, false, "transaction"})
			t.pre, t.post = append(t.pre, 0), append(t.post, 0)
		}
		t.keys = append(t.keys, key{systemProgram, false, false, "transaction"})
		t.pre, t.post = append(t.pre, 1), append(t.post, 1)
	case domain.USDC:
		payerATA := randomKey()
		t.keys = []key{{payer, true, true, "transaction"}, {payerATA, false, true, "transaction"},
			{c.cfg.USDCTokenAccount, false, true, "transaction"}}
		t.pre = []int64{10_000_000_000, 2_039_280, 2_039_280}
		t.post = []int64{10_000_000_000 - fee, 2_039_280, 2_039_280}
		if r.Reference != "" {
			t.keys = append(t.keys, key{r.Reference, false, false, "transaction"})
			t.pre, t.post = append(t.pre, 0), append(t.post, 0)
		}
		t.keys = append(t.keys, key{tokenProgram, false, false, "transaction"})
		t.pre, t.post = append(t.pre, 1), append(t.post, 1)
		const payerStart = 1_000_000_000
		t.preTok = []tokBal{c.tok(1, payer, payerStart), c.tok(2, c.cfg.Wallet, 0)}
		t.postTok = []tokBal{c.tok(1, payer, payerStart-credited), c.tok(2, c.cfg.Wallet, credited)}
	}
	c.txs[t.sig] = t
	c.log = append(c.log, t)
	return TransferResponse{Signature: t.sig, FinalizedAt: t.created.Add(c.cfg.FinalityDelay)}, nil
}

func (c *Chain) tok(idx int, owner string, amount int64) tokBal {
	b := tokBal{AccountIndex: idx, Mint: c.cfg.USDCMint, Owner: owner, ProgramID: tokenProgram}
	b.UITokenAmount.Amount = strconv.FormatInt(amount, 10)
	b.UITokenAmount.Decimals = 6
	return b
}

func (c *Chain) finalized(t *tx) bool { return !c.now().Before(t.created.Add(c.cfg.FinalityDelay)) }

func (c *Chain) mentions(t *tx, addr string) bool {
	for _, k := range t.keys {
		if k.Pubkey == addr {
			return true
		}
	}
	return false
}

type rpcReq struct {
	ID     json.RawMessage   `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
}

// ServeHTTP answers JSON-RPC on POST / and the simulate endpoints.
func (c *Chain) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/health":
		_, _ = w.Write([]byte("ok"))
	case r.Method == http.MethodPost && r.URL.Path == "/simulate/transfer":
		var req TransferRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := c.Transfer(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, res)
	case r.Method == http.MethodPost && r.URL.Path == "/":
		c.rpc(w, r)
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (c *Chain) rpc(w http.ResponseWriter, r *http.Request) {
	var req rpcReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "parse error"}})
		return
	}
	reply := func(result any) { writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) }
	fail := func(code int, msg string) {
		writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": code, "message": msg}})
	}
	str := func(i int) string {
		var s string
		if i < len(req.Params) {
			_ = json.Unmarshal(req.Params[i], &s)
		}
		return s
	}
	var opts struct {
		Commitment string `json:"commitment"`
		Limit      int    `json:"limit"`
		Until      string `json:"until"`
		Before     string `json:"before"`
	}
	if len(req.Params) > 1 {
		_ = json.Unmarshal(req.Params[1], &opts)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch req.Method {
	case "getHealth":
		reply("ok")
	case "getSignaturesForAddress":
		addr := str(0)
		if opts.Limit <= 0 || opts.Limit > 1000 {
			opts.Limit = 1000
		}
		out := []map[string]any{}
		started := opts.Before == ""
		for i := len(c.log) - 1; i >= 0; i-- {
			t := c.log[i]
			if !started {
				started = t.sig == opts.Before
				continue
			}
			if t.sig == opts.Until {
				break
			}
			if !c.mentions(t, addr) || (opts.Commitment != "confirmed" && !c.finalized(t)) {
				continue
			}
			var e any
			if t.failed {
				e = map[string]any{"InstructionError": []any{0, map[string]any{"Custom": 1}}}
			}
			status := "confirmed"
			if c.finalized(t) {
				status = "finalized"
			}
			out = append(out, map[string]any{"signature": t.sig, "slot": t.slot, "err": e,
				"blockTime": t.created.Unix(), "confirmationStatus": status, "memo": nil})
			if len(out) == opts.Limit {
				break
			}
		}
		reply(out)
	case "getTransaction":
		t, ok := c.txs[str(0)]
		if !ok || (opts.Commitment != "confirmed" && !c.finalized(t)) {
			reply(nil)
			return
		}
		var e any
		if t.failed {
			e = map[string]any{"InstructionError": []any{0, map[string]any{"Custom": 1}}}
		}
		reply(map[string]any{
			"slot": t.slot, "blockTime": t.created.Unix(), "version": 0,
			"meta": map[string]any{"err": e, "fee": fee, "preBalances": t.pre, "postBalances": t.post,
				"preTokenBalances": nonNil(t.preTok), "postTokenBalances": nonNil(t.postTok), "logMessages": []string{}},
			"transaction": map[string]any{"signatures": []string{t.sig},
				"message": map[string]any{"accountKeys": t.keys, "instructions": []any{}}},
		})
	default:
		fail(-32601, "method not found: "+req.Method)
	}
}

func nonNil(b []tokBal) []tokBal {
	if b == nil {
		return []tokBal{}
	}
	return b
}
