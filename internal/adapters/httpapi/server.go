// Package httpapi is the HTTP adapter: donation API, admin panel API, audio files,
// the overlay WebSocket and a small test page that listens to the WebSocket.
package httpapi

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/domain"
)

//go:embed web
var webFS embed.FS

// Server wires the use cases to routes.
type Server struct {
	Charges    *app.ChargeService
	Admin      *app.AdminService
	Store      app.Store
	Settings   app.Settings
	AdminToken string
	Sandbox    bool
	Audio      http.Handler
	Overlay    http.Handler
	Log        *slog.Logger
	// ChargeLimiter limits POST /api/charges per client; nil means no limit.
	ChargeLimiter *RateLimiter
	// CORS lists the origins allowed to call the donor routes from another domain; nil or empty
	// sends no CORS headers.
	CORS *CORS
	// Streamer is shown at the top of the donation page (GET /api/config).
	Streamer StreamerProfile
}

// StreamerProfile is the public name and photo of the streamer. Empty fields go out as null.
type StreamerProfile struct {
	Name      string
	AvatarURL string
}

// Handler returns the router.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "sandbox": s.Sandbox})
	})
	mux.HandleFunc("GET /api/config", s.config)
	mux.Handle("POST /api/charges", s.ChargeLimiter.Wrap(http.HandlerFunc(s.createCharge)))
	mux.HandleFunc("GET /api/charges/{id}", s.getCharge)
	mux.HandleFunc("POST /api/admin/alerts/test", s.admin(s.testAlert))
	mux.HandleFunc("POST /api/admin/alerts/{id}/skip", s.admin(s.skipAlert))
	mux.HandleFunc("GET /api/admin/alerts", s.admin(s.listAlerts))
	if s.Audio != nil {
		mux.Handle("GET /audio/", http.StripPrefix("/audio", s.Audio))
	}
	if s.Overlay != nil {
		mux.Handle("GET /overlay/ws", s.Overlay)
	}
	if s.Sandbox { // the test page is a sandbox tool (finding 11)
		sub, _ := fs.Sub(webFS, "web")
		mux.Handle("GET /overlay/test", http.RedirectHandler("/overlay/test/", http.StatusFound))
		mux.Handle("GET /overlay/test/", http.StripPrefix("/overlay/test/", http.FileServer(http.FS(sub))))
	}
	return s.logRequests(s.CORS.Wrap(mux))
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if r.URL.Path != "/healthz" && !strings.HasPrefix(r.URL.Path, "/overlay/ws") {
			s.Log.Debug("http", "method", r.Method, "path", r.URL.Path, "dur", time.Since(start))
		}
	})
}

type errorBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
	Field string `json:"field,omitempty"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	switch {
	case errors.As(err, &ve):
		writeJSON(w, http.StatusUnprocessableEntity, errorBody{Error: ve.Error(), Code: "validation", Field: ve.Field})
	case errors.Is(err, app.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: "not found", Code: "not_found"})
	case errors.Is(err, app.ErrNotSkippable):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "not_skippable"})
	default:
		s.Log.Error("request failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal error", Code: "internal"})
	}
}

func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if s.AdminToken == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(s.AdminToken)) != 1 {
			writeJSON(w, http.StatusUnauthorized, errorBody{Error: "invalid admin token", Code: "unauthorized"})
			return
		}
		h(w, r)
	}
}

func decode(r *http.Request, v any) error {
	if r.ContentLength == 0 {
		return nil
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<10))
	if err := dec.Decode(v); err != nil {
		return &domain.ValidationError{Field: "body", Reason: "JSON inválido"}
	}
	return nil
}

func (s *Server) config(w http.ResponseWriter, r *http.Request) {
	mins := map[string]string{}
	for a, u := range s.Settings.Minimums {
		mins[string(a)] = domain.Amount{Asset: a, Units: u}.Value()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"assets": []string{"SOL", "USDC"}, "minimums": mins, "wallet": s.Settings.WalletAddress,
		"maxDonorName": domain.MaxDonorNameRunes, "maxMessage": domain.MaxMessageRunes, "sandbox": s.Sandbox,
		"streamer": map[string]*string{"name": nullable(s.Streamer.Name), "avatarUrl": nullable(s.Streamer.AvatarURL)},
	})
}

func nullable(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// chargeReq is the body of POST /api/charges. A missing, null or blank donorName (or just the
// word "Anônimo") opens an anonymous charge.
type chargeReq struct {
	DonorName string `json:"donorName"`
	Message   string `json:"message"`
	Asset     string `json:"asset"`
	Amount    string `json:"amount"`
}

type chargeResp struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// DonorName and Message are null for an anonymous charge.
	DonorName    *string    `json:"donorName"`
	Message      *string    `json:"message"`
	Anonymous    bool       `json:"anonymous"`
	Amount       amountJSON `json:"amount"`
	Reference    string     `json:"reference"`
	SolanaPayURL string     `json:"solanaPayUrl"`
	ExpiresAt    time.Time  `json:"expiresAt"`
	PaidAt       *time.Time `json:"paidAt"`
	Signature    string     `json:"signature,omitempty"`
	// Payment is what actually arrived; belowMinimum means it was recorded but shows no alert.
	Payment *paymentJSON `json:"payment,omitempty"`
}

type paymentJSON struct {
	Amount       amountJSON `json:"amount"`
	BelowMinimum bool       `json:"belowMinimum"`
}

type amountJSON struct {
	Value   string `json:"value"`
	Asset   string `json:"asset"`
	Display string `json:"display"`
}

func toAmount(a domain.Amount) amountJSON {
	return amountJSON{Value: a.Value(), Asset: string(a.Asset), Display: a.Display()}
}

func toChargeResp(v app.ChargeView) chargeResp {
	c := v.Charge
	r := chargeResp{ID: c.ID, Status: string(v.Status), Anonymous: c.Anonymous(),
		Amount: toAmount(c.Amount), Reference: c.Reference, SolanaPayURL: v.SolanaPayURL,
		ExpiresAt: c.ExpiresAt, PaidAt: c.PaidAt, Signature: c.Signature}
	if !r.Anonymous {
		r.DonorName, r.Message = &c.DonorName, &c.Message
	}
	return r
}

func (s *Server) createCharge(w http.ResponseWriter, r *http.Request) {
	var req chargeReq
	if err := decode(r, &req); err != nil {
		s.fail(w, err)
		return
	}
	v, err := s.Charges.Create(r.Context(), app.CreateChargeInput{DonorName: req.DonorName, Message: req.Message,
		Asset: req.Asset, Amount: req.Amount})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toChargeResp(v))
}

func (s *Server) getCharge(w http.ResponseWriter, r *http.Request) {
	v, err := s.Charges.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	resp := toChargeResp(v)
	if v.Charge.Signature != "" {
		if d, err := s.Store.GetDonation(r.Context(), v.Charge.Signature); err == nil {
			resp.Payment = &paymentJSON{Amount: toAmount(d.Amount), BelowMinimum: d.BelowMinimum}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type alertResp struct {
	ID        string     `json:"id"`
	Status    string     `json:"status"`
	DonorName *string    `json:"donorName"`
	Message   *string    `json:"message"`
	Amount    amountJSON `json:"amount"`
	Anonymous bool       `json:"anonymous"`
	Test      bool       `json:"test"`
	Tier      string     `json:"tier"`
	Audio     any        `json:"audio"`
	Signature string     `json:"signature,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

func toAlertResp(a domain.Alert) alertResp {
	r := alertResp{ID: a.ID, Status: string(a.Status), Amount: toAmount(a.Amount), Anonymous: a.Anonymous,
		Test: a.Test, Tier: a.Tier, Signature: a.Signature, CreatedAt: a.CreatedAt}
	if !a.Anonymous {
		r.DonorName, r.Message = &a.DonorName, &a.Message
	}
	if a.Audio != nil {
		r.Audio = map[string]any{"url": a.Audio.URL, "mime": a.Audio.Mime, "durationMs": a.Audio.DurationMs}
	}
	return r
}

func (s *Server) testAlert(w http.ResponseWriter, r *http.Request) {
	var req chargeReq
	if err := decode(r, &req); err != nil {
		s.fail(w, err)
		return
	}
	a, err := s.Admin.CreateTestAlert(r.Context(), app.TestAlertInput{DonorName: req.DonorName, Message: req.Message,
		Asset: req.Asset, Amount: req.Amount})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAlertResp(a))
}

func (s *Server) skipAlert(w http.ResponseWriter, r *http.Request) {
	if err := s.Admin.Skip(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request) {
	statuses := []domain.AlertStatus{domain.AlertPlaying, domain.AlertReady, domain.AlertQueued}
	if st := r.URL.Query().Get("status"); st != "" {
		statuses = []domain.AlertStatus{domain.AlertStatus(st)}
	}
	out := []alertResp{}
	for _, st := range statuses {
		list, err := s.Store.AlertsByStatus(r.Context(), st, 100)
		if err != nil {
			s.fail(w, err)
			return
		}
		for _, a := range list {
			out = append(out, toAlertResp(a))
		}
	}
	writeJSON(w, http.StatusOK, out)
}
