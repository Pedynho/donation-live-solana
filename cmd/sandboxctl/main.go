// Command sandboxctl drives the sandbox: it simulates donations and acts as a test overlay.
//
//	sandboxctl donate --name Fulano --message "Salve" --asset SOL --amount 0.5
//	sandboxctl donate --name "" --asset SOL --amount 0.5   # anonymous (no name)
//	sandboxctl anon --asset USDC --amount 5
//	sandboxctl watch           # connects as an overlay and prints alerts
//	sandboxctl e2e             # full flow check, exits 1 on failure
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type opts struct {
	api, chain, overlayToken, adminToken string
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	o := opts{}
	fs.StringVar(&o.api, "api", getenv("SANDBOX_API", "http://localhost:8080"), "donation service URL")
	fs.StringVar(&o.chain, "chain", getenv("SANDBOX_CHAIN", "http://localhost:8899"), "mock Solana RPC URL")
	fs.StringVar(&o.overlayToken, "overlay-token", getenv("OVERLAY_TOKEN", "sandbox-overlay"), "overlay token")
	fs.StringVar(&o.adminToken, "admin-token", getenv("ADMIN_TOKEN", "sandbox-admin"), "admin token")
	name := fs.String("name", "Fulano", "donor name")
	message := fs.String("message", "Salve, manda um abraço!", "message")
	asset := fs.String("asset", "SOL", "SOL or USDC")
	amount := fs.String("amount", "0.5", "amount asked in the charge")
	pay := fs.String("pay", "", "amount actually paid (defaults to --amount)")
	payAsset := fs.String("pay-asset", "", "asset actually paid (defaults to --asset)")
	wait := fs.Duration("wait", 30*time.Second, "how long to wait for the charge to be paid (0 = don't wait)")
	fast := fs.Bool("fast", false, "watch: send alert.ended right away instead of after the audio")
	_ = fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var err error
	switch cmd {
	case "donate":
		_, err = donate(ctx, o, *name, *message, *asset, *amount, *pay, *payAsset, *wait)
	case "anon":
		var sig string
		sig, err = transfer(ctx, o, *asset, *amount, "")
		if err == nil {
			fmt.Printf("transferência sem referência criada: %s (%s %s)\n", sig, *amount, *asset)
		}
	case "watch":
		err = watch(ctx, o, *fast)
	case "e2e":
		err = e2e(ctx, o)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ERRO:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: sandboxctl donate|anon|watch|e2e [flags]")
	os.Exit(2)
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func postJSON(ctx context.Context, u, token string, in, out any) error {
	b, _ := json.Marshal(in)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("POST %s: %d %s", u, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if out != nil {
		return json.Unmarshal(body, out)
	}
	return nil
}

func getJSON(ctx context.Context, u string, out any) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("GET %s: %d", u, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type charge struct {
	Payment *struct {
		BelowMinimum bool `json:"belowMinimum"`
	} `json:"payment"`
	ID           string  `json:"id"`
	Status       string  `json:"status"`
	DonorName    *string `json:"donorName"`
	Anonymous    bool    `json:"anonymous"`
	Reference    string  `json:"reference"`
	SolanaPayURL string  `json:"solanaPayUrl"`
	Signature    string  `json:"signature"`
	// SawConfirming is set by donate when the charge read "confirming" while it waited.
	SawConfirming bool `json:"-"`
}

func transfer(ctx context.Context, o opts, asset, amount, ref string) (string, error) {
	var out struct {
		Signature string `json:"signature"`
	}
	err := postJSON(ctx, o.chain+"/simulate/transfer", "", map[string]string{"asset": asset, "amount": amount, "reference": ref}, &out)
	return out.Signature, err
}

// donate opens a charge on the service and pays it on the mock chain with the charge's reference.
func donate(ctx context.Context, o opts, name, message, asset, amount, pay, payAsset string, wait time.Duration) (charge, error) {
	var c charge
	body := map[string]any{"donorName": name, "message": message, "asset": asset, "amount": amount}
	if name == "" {
		body["donorName"] = nil // anonymous
	}
	if err := postJSON(ctx, o.api+"/api/charges", "", body, &c); err != nil {
		return c, err
	}
	fmt.Printf("cobrança %s criada\n  link: %s\n", c.ID, c.SolanaPayURL)
	if pay == "" {
		pay = amount
	}
	if payAsset == "" {
		payAsset = asset
	}
	sig, err := transfer(ctx, o, payAsset, pay, c.Reference)
	if err != nil {
		return c, err
	}
	fmt.Printf("pagamento simulado na blockchain falsa: %s %s, assinatura %s\n", pay, payAsset, sig)
	if wait <= 0 {
		return c, nil
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		saw := c.SawConfirming
		if err := getJSON(ctx, o.api+"/api/charges/"+c.ID, &c); err != nil {
			return c, err
		}
		c.SawConfirming = saw || c.Status == "confirming"
		if c.Status == "confirming" && !saw {
			fmt.Printf("cobrança confirmando (transação vista, ainda não finalizada)\n")
		}
		if c.Status == "paid" {
			fmt.Printf("cobrança paga (transação finalizada e registrada)\n")
			return c, nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return c, fmt.Errorf("cobrança %s ainda %s depois de %s", c.ID, c.Status, wait)
}

// checkCORS sends a preflight from the allowed origin and one from another origin.
func checkCORS(ctx context.Context, o opts, origin string) error {
	preflight := func(from string) (string, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodOptions, o.api+"/api/charges", nil)
		req.Header.Set("Origin", from)
		req.Header.Set("Access-Control-Request-Method", "POST")
		req.Header.Set("Access-Control-Request-Headers", "content-type")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		resp.Body.Close()
		return resp.Header.Get("Access-Control-Allow-Origin"), nil
	}
	got, err := preflight(origin)
	if err != nil {
		return err
	}
	if got != origin {
		return fmt.Errorf("CORS: preflight de %s recebeu Access-Control-Allow-Origin %q", origin, got)
	}
	if got, _ := preflight("https://outra-origem.example"); got != "" {
		return fmt.Errorf("CORS: outra origem recebeu %q", got)
	}
	return nil
}

type play struct {
	Type      string  `json:"type"`
	Version   int     `json:"version"`
	AlertID   string  `json:"alertId"`
	DonorName *string `json:"donorName"`
	Message   *string `json:"message"`
	Amount    struct {
		Value, Asset, Display string
	} `json:"amount"`
	Audio *struct {
		URL        string `json:"url"`
		Mime       string `json:"mime"`
		DurationMs int    `json:"durationMs"`
	} `json:"audio"`
	Tier string `json:"tier"`
}

func (p play) String() string {
	name, msg := "(anônimo)", ""
	if p.DonorName != nil {
		name = *p.DonorName
	}
	if p.Message != nil {
		msg = *p.Message
	}
	audio := "sem áudio"
	if p.Audio != nil {
		audio = fmt.Sprintf("%s, %d ms, %s", p.Audio.Mime, p.Audio.DurationMs, p.Audio.URL)
	}
	return fmt.Sprintf("alert.play %s: %s doou %s: %q [%s]", p.AlertID, name, p.Amount.Display, msg, audio)
}

type overlay struct {
	conn *websocket.Conn
}

func connectOverlay(ctx context.Context, o opts) (*overlay, error) {
	u, _ := url.Parse(o.api)
	u.Scheme = strings.Replace(u.Scheme, "http", "ws", 1)
	u.Path = "/overlay/ws" // the token goes in hello, not in the URL
	conn, _, err := websocket.Dial(ctx, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("overlay websocket: %w", err)
	}
	conn.SetReadLimit(1 << 20)
	if err := wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": 1, "token": o.overlayToken}); err != nil {
		return nil, err
	}
	return &overlay{conn: conn}, nil
}

func (ov *overlay) send(ctx context.Context, typ, id string) error {
	return wsjson.Write(ctx, ov.conn, map[string]any{"type": typ, "version": 1, "alertId": id})
}

// next returns the next alert.play, answering pings on the way.
func (ov *overlay) next(ctx context.Context) (play, error) {
	for {
		var raw json.RawMessage
		if err := wsjson.Read(ctx, ov.conn, &raw); err != nil {
			return play{}, err
		}
		var p play
		_ = json.Unmarshal(raw, &p)
		switch p.Type {
		case "ping":
			_ = wsjson.Write(ctx, ov.conn, map[string]any{"type": "pong", "version": 1})
		case "alert.play":
			return p, nil
		default:
			fmt.Printf("← %s\n", raw)
		}
	}
}

func watch(ctx context.Context, o opts, fast bool) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ov, err := connectOverlay(ctx, o)
	if err != nil {
		return err
	}
	fmt.Println("conectado como overlay; esperando alertas (Ctrl+C para sair)")
	for {
		p, err := ov.next(ctx)
		if err != nil {
			return err
		}
		fmt.Println(p)
		_ = ov.send(ctx, "alert.started", p.AlertID)
		if !fast && p.Audio != nil {
			time.Sleep(time.Duration(p.Audio.DurationMs) * time.Millisecond)
		}
		_ = ov.send(ctx, "alert.ended", p.AlertID)
	}
}

// e2e runs the whole sandbox flow and checks each step.
func e2e(ctx context.Context, o opts) error {
	step := func(s string) { fmt.Println("==>", s) }
	ok := func(s string) { fmt.Println("    ok:", s) }

	step("serviço no ar")
	var health map[string]any
	if err := getJSON(ctx, o.api+"/healthz", &health); err != nil {
		return err
	}
	if health["sandbox"] != true {
		return errors.New("o serviço não está em modo sandbox")
	}
	ok("healthz")

	step("conectar como overlay")
	ov, err := connectOverlay(ctx, o)
	if err != nil {
		return err
	}
	defer ov.conn.CloseNow()
	time.Sleep(300 * time.Millisecond)
	ok("hello enviado")

	expect := func(what string, check func(play) error) (play, error) {
		wctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		p, err := ov.next(wctx)
		if err != nil {
			return p, fmt.Errorf("%s: nenhum alert.play: %w", what, err)
		}
		fmt.Println("   ", p)
		if err := check(p); err != nil {
			return p, fmt.Errorf("%s: %w", what, err)
		}
		_ = ov.send(ctx, "alert.started", p.AlertID)
		_ = ov.send(ctx, "alert.ended", p.AlertID)
		return p, nil
	}

	step("configuração da página do doador")
	var cfg struct {
		Streamer struct {
			Name      *string `json:"name"`
			AvatarURL *string `json:"avatarUrl"`
		} `json:"streamer"`
	}
	if err := getJSON(ctx, o.api+"/api/config", &cfg); err != nil {
		return err
	}
	if cfg.Streamer.Name == nil || *cfg.Streamer.Name == "" {
		return errors.New("GET /api/config deveria trazer streamer.name no sandbox")
	}
	ok(fmt.Sprintf("streamer.name=%q", *cfg.Streamer.Name))
	if origin := getenv("SANDBOX_CORS_ORIGIN", "http://localhost:5173"); origin != "" {
		if err := checkCORS(ctx, o, origin); err != nil {
			return err
		}
		ok("CORS liberado para " + origin + " e negado para outra origem")
	}

	step("doação em SOL com mensagem, paga e finalizada")
	name := fmt.Sprintf("E2E %d", time.Now().Unix()%100000)
	c, err := donate(ctx, o, name, "Teste de ponta a ponta", "SOL", "0.5", "", "", 60*time.Second)
	if err != nil {
		return err
	}
	p, err := expect("doação SOL", func(p play) error {
		if p.DonorName == nil || *p.DonorName != name || p.Message == nil || *p.Message != "Teste de ponta a ponta" {
			return fmt.Errorf("nome ou mensagem errados")
		}
		if p.Amount.Display != "0,5 SOL" || p.Amount.Value != "0.5" || p.Version != 1 || p.Tier == "" {
			return fmt.Errorf("valor errado: %+v", p.Amount)
		}
		if p.Audio == nil || p.Audio.DurationMs <= 0 {
			return errors.New("alerta sem áudio")
		}
		return nil
	})
	if err != nil {
		return err
	}
	// The audio URL uses PUBLIC_BASE_URL (what OBS sees); inside Docker, fetch the same path from --api.
	audioURL := p.Audio.URL
	if u, err := url.Parse(p.Audio.URL); err == nil {
		audioURL = strings.TrimRight(o.api, "/") + u.Path
	}
	resp, err := http.Get(audioURL)
	if err != nil {
		return fmt.Errorf("baixar áudio: %w", err)
	}
	audio, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(audio) < 1000 || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		return fmt.Errorf("áudio: status %d, %d bytes, CORS %q", resp.StatusCode, len(audio), resp.Header.Get("Access-Control-Allow-Origin"))
	}
	ok(fmt.Sprintf("cobrança %s paga, alert.play recebido, áudio de %d bytes com CORS", c.ID, len(audio)))
	if !c.SawConfirming {
		return errors.New("a cobrança deveria passar por status confirming antes de paid")
	}
	ok("status confirming visto antes de paid")
	if !strings.Contains(c.SolanaPayURL, "label=") || strings.Contains(c.SolanaPayURL, "+") {
		return fmt.Errorf("label do link Solana Pay deveria usar %%20: %s", c.SolanaPayURL)
	}
	ok("label do link Solana Pay com %20")

	step("doação sem nome: cobrança anônima chega ao overlay como anônima")
	anon, err := donate(ctx, o, "", "mensagem que não deve aparecer", "SOL", "0.2", "", "", 60*time.Second)
	if err != nil {
		return err
	}
	if !anon.Anonymous || anon.DonorName != nil {
		return fmt.Errorf("cobrança sem nome deveria vir anonymous=true e donorName null: %+v", anon)
	}
	if _, err := expect("sem nome", func(p play) error {
		if p.DonorName != nil || p.Message != nil || p.Amount.Display != "0,2 SOL" {
			return fmt.Errorf("sem nome deveria chegar com donorName e message null: %s", p)
		}
		return nil
	}); err != nil {
		return err
	}
	ok("cobrança paga e alerta anônimo (donorName e message null)")

	step("doação em USDC, doador mudou o valor na carteira")
	_, err = donate(ctx, o, name+" U", "", "USDC", "5", "7.25", "", 60*time.Second)
	if err != nil {
		return err
	}
	if _, err := expect("doação USDC", func(p play) error {
		if p.Amount.Display != "7,25 USDC" {
			return fmt.Errorf("valor deveria vir do saldo (7,25 USDC), veio %s", p.Amount.Display)
		}
		return nil
	}); err != nil {
		return err
	}
	ok("valor lido da diferença de saldo")

	step("doação abaixo do mínimo: gravada, sem alerta")
	below, err := donate(ctx, o, name+" B", "", "SOL", "0.1", "0.05", "", 60*time.Second)
	if err != nil {
		return err
	}
	if below.Payment == nil || !below.Payment.BelowMinimum {
		return errors.New("a cobrança deveria mostrar payment.belowMinimum=true")
	}
	ok("cobrança mostra payment.belowMinimum=true")

	step("transferência sem referência: doação anônima com voz")
	if _, err := transfer(ctx, o, "SOL", "0.3", ""); err != nil {
		return err
	}
	if _, err := expect("anônima", func(p play) error {
		if p.DonorName != nil || p.Message != nil {
			return errors.New("anônima deveria vir com donorName e message null")
		}
		if p.Amount.Display != "0,3 SOL" || p.Audio == nil {
			return fmt.Errorf("anônima: %+v", p)
		}
		return nil
	}); err != nil {
		return err
	}
	ok("a doação abaixo do mínimo não gerou alerta (o próximo alerta foi a anônima)")

	step("alerta de teste do painel")
	if err := postJSON(ctx, o.api+"/api/admin/alerts/test", o.adminToken, map[string]string{"donorName": "Painel"}, nil); err != nil {
		return err
	}
	if _, err := expect("teste", func(p play) error {
		if p.DonorName == nil || *p.DonorName != "Painel" {
			return errors.New("alerta de teste errado")
		}
		return nil
	}); err != nil {
		return err
	}
	ok("POST /api/admin/alerts/test")

	fmt.Println("\nSANDBOX OK: fluxo completo até alert.play")
	return nil
}
