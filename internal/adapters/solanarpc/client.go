// Package solanarpc is the ChainReader adapter over Solana JSON-RPC (Helius, another provider,
// or the sandbox mock). It reads finalized transactions with jsonParsed encoding.
package solanarpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
)

// Client talks JSON-RPC over HTTP.
type Client struct {
	URL  string
	HTTP *http.Client
	id   atomic.Int64
}

// New returns a client for url.
func New(url string) *Client {
	return &Client{URL: url, HTTP: &http.Client{Timeout: 15 * time.Second}}
}

var _ app.ChainReader = (*Client)(nil)

// Endpoint is the RPC address without path, query or credentials, safe for logs. Providers such as
// Helius put the API key in the query string.
func (c *Client) Endpoint() string {
	u, err := url.Parse(c.URL)
	if err != nil || u.Host == "" {
		return "(invalid url)"
	}
	return u.Scheme + "://" + u.Host
}

// transportError drops the request URL (and so the API key) that net/http puts in *url.Error.
func transportError(method string, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return fmt.Errorf("rpc %s: %w", method, err)
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  []any  `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message) }

type rpcResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

func (c *Client) call(ctx context.Context, method string, params []any, out any) error {
	body, _ := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: c.id.Add(1), Method: method, Params: params})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return transportError(method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return transportError(method, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return transportError(method, err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("rpc %s: http %d", method, resp.StatusCode)
	}
	var r rpcResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("rpc %s: %w", method, err)
	}
	if r.Error != nil {
		return r.Error
	}
	return json.Unmarshal(r.Result, out)
}

// accountKey accepts both jsonParsed objects ({"pubkey": ..., "signer": ...}) and plain strings.
type accountKey struct {
	Pubkey string
	Signer bool
}

func (k *accountKey) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*k = accountKey{Pubkey: s}
		return nil
	}
	var o struct {
		Pubkey string `json:"pubkey"`
		Signer bool   `json:"signer"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	*k = accountKey{Pubkey: o.Pubkey, Signer: o.Signer}
	return nil
}

type tokenBalance struct {
	AccountIndex  int    `json:"accountIndex"`
	Mint          string `json:"mint"`
	Owner         string `json:"owner"`
	UITokenAmount struct {
		Amount string `json:"amount"`
	} `json:"uiTokenAmount"`
}

type txResult struct {
	Slot      uint64 `json:"slot"`
	BlockTime *int64 `json:"blockTime"`
	Meta      *struct {
		Err               json.RawMessage `json:"err"`
		PreBalances       []int64         `json:"preBalances"`
		PostBalances      []int64         `json:"postBalances"`
		PreTokenBalances  []tokenBalance  `json:"preTokenBalances"`
		PostTokenBalances []tokenBalance  `json:"postTokenBalances"`
		LoadedAddresses   *struct {
			Writable []string `json:"writable"`
			Readonly []string `json:"readonly"`
		} `json:"loadedAddresses"`
	} `json:"meta"`
	Transaction struct {
		Signatures []string `json:"signatures"`
		Message    struct {
			AccountKeys []accountKey `json:"accountKeys"`
		} `json:"message"`
	} `json:"transaction"`
}

// FinalizedTransaction calls getTransaction with commitment finalized; a null result means not finalized yet.
func (c *Client) FinalizedTransaction(ctx context.Context, sig string) (*app.ChainTransaction, error) {
	var res *txResult
	err := c.call(ctx, "getTransaction", []any{sig, map[string]any{
		"commitment": "finalized", "encoding": "jsonParsed", "maxSupportedTransactionVersion": 0,
	}}, &res)
	if err != nil {
		return nil, err
	}
	if res == nil || res.Meta == nil {
		return nil, app.ErrNotFinalized
	}
	return parseTransaction(sig, res)
}

func parseTransaction(sig string, r *txResult) (*app.ChainTransaction, error) {
	keys := make([]string, 0, len(r.Transaction.Message.AccountKeys))
	var signers []string
	for _, k := range r.Transaction.Message.AccountKeys {
		keys = append(keys, k.Pubkey)
		if k.Signer {
			signers = append(signers, k.Pubkey)
		}
	}
	// With base64/json encodings, v0 lookup-table addresses come in loadedAddresses; jsonParsed
	// already lists them in accountKeys. Append only when the balances show keys are missing.
	if la := r.Meta.LoadedAddresses; la != nil && len(keys) < len(r.Meta.PostBalances) {
		keys = append(keys, la.Writable...)
		keys = append(keys, la.Readonly...)
	}
	tx := &app.ChainTransaction{
		Signature: sig, Slot: r.Slot, AccountKeys: keys, Signers: signers, SOLDeltas: map[string]int64{},
		Failed: len(r.Meta.Err) > 0 && string(r.Meta.Err) != "null",
	}
	if r.BlockTime != nil {
		t := time.Unix(*r.BlockTime, 0).UTC()
		tx.BlockTime = &t
	}
	for i := range keys {
		if i < len(r.Meta.PreBalances) && i < len(r.Meta.PostBalances) {
			if d := r.Meta.PostBalances[i] - r.Meta.PreBalances[i]; d != 0 {
				tx.SOLDeltas[keys[i]] += d
			}
		}
	}
	type key struct {
		idx  int
		mint string
	}
	deltas := map[key]*app.TokenDelta{}
	var order []key
	apply := func(list []tokenBalance, sign int64) error {
		for _, b := range list {
			amt, err := strconv.ParseInt(b.UITokenAmount.Amount, 10, 64)
			if err != nil {
				return fmt.Errorf("token amount %q: %w", b.UITokenAmount.Amount, err)
			}
			k := key{b.AccountIndex, b.Mint}
			d, ok := deltas[k]
			if !ok {
				acct := ""
				if b.AccountIndex < len(keys) {
					acct = keys[b.AccountIndex]
				}
				d = &app.TokenDelta{Account: acct, Mint: b.Mint}
				deltas[k] = d
				order = append(order, k)
			}
			if b.Owner != "" {
				d.Owner = b.Owner
			}
			d.Delta += sign * amt
		}
		return nil
	}
	if err := apply(r.Meta.PreTokenBalances, -1); err != nil {
		return nil, err
	}
	if err := apply(r.Meta.PostTokenBalances, +1); err != nil {
		return nil, err
	}
	for _, k := range order {
		if d := deltas[k]; d.Delta != 0 {
			tx.TokenDeltas = append(tx.TokenDeltas, *d)
		}
	}
	return tx, nil
}

// RecentSignatures calls getSignaturesForAddress with commitment finalized.
func (c *Client) RecentSignatures(ctx context.Context, address, before, until string, limit int) ([]app.SignatureInfo, error) {
	opts := map[string]any{"commitment": "finalized", "limit": limit}
	if before != "" {
		opts["before"] = before
	}
	if until != "" {
		opts["until"] = until
	}
	return c.signatures(ctx, address, opts)
}

// ConfirmedSignatures calls getSignaturesForAddress with commitment confirmed (the Solana Pay
// way to find a payment by its reference before it is finalized).
func (c *Client) ConfirmedSignatures(ctx context.Context, address string, limit int) ([]app.SignatureInfo, error) {
	return c.signatures(ctx, address, map[string]any{"commitment": "confirmed", "limit": limit})
}

func (c *Client) signatures(ctx context.Context, address string, opts map[string]any) ([]app.SignatureInfo, error) {
	var res []struct {
		Signature string          `json:"signature"`
		Slot      uint64          `json:"slot"`
		Err       json.RawMessage `json:"err"`
	}
	if err := c.call(ctx, "getSignaturesForAddress", []any{address, opts}, &res); err != nil {
		return nil, err
	}
	out := make([]app.SignatureInfo, 0, len(res))
	for _, r := range res {
		out = append(out, app.SignatureInfo{Signature: r.Signature, Slot: r.Slot,
			Failed: len(r.Err) > 0 && string(r.Err) != "null"})
	}
	return out, nil
}
