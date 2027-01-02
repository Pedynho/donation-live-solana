package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnonymousChargeHasNullNameAndMessage(t *testing.T) {
	srv := newServer(t)
	for _, body := range []string{
		`{"donorName":null,"message":"oi","asset":"SOL","amount":"0.5"}`,
		`{"message":"oi","asset":"SOL","amount":"0.5"}`,
		`{"donorName":"  ","asset":"SOL","amount":"0.5"}`,
		`{"donorName":"Anônimo","message":"oi","asset":"SOL","amount":"0.5"}`,
	} {
		code, c := do(t, "POST", srv.URL+"/api/charges", "", body)
		if code != 201 || c["anonymous"] != true || c["donorName"] != nil || c["message"] != nil {
			t.Fatalf("%s: %d %v", body, code, c)
		}
		code, got := do(t, "GET", srv.URL+"/api/charges/"+c["id"].(string), "", "")
		if code != 200 || got["anonymous"] != true || got["donorName"] != nil || got["message"] != nil {
			t.Fatalf("GET %s: %d %v", body, code, got)
		}
	}
	code, named := do(t, "POST", srv.URL+"/api/charges", "", `{"donorName":"Ana","asset":"SOL","amount":"0.5"}`)
	if code != 201 || named["anonymous"] != false || named["donorName"] != "Ana" || named["message"] != "" {
		t.Fatalf("named: %d %v", code, named)
	}
}

func TestConfigHasStreamerNameAndAvatar(t *testing.T) {
	srv := newServer(t)
	_, cfg := do(t, "GET", srv.URL+"/api/config", "", "")
	st, ok := cfg["streamer"].(map[string]any)
	if !ok || st["name"] != nil || st["avatarUrl"] != nil {
		t.Fatalf("unset streamer must come as nulls: %v", cfg["streamer"])
	}
	s := newAPI(t)
	s.Streamer = StreamerProfile{Name: "Afonso", AvatarURL: "https://cdn.exemplo.com/afonso.png"}
	srv2 := httptest.NewServer(s.Handler())
	defer srv2.Close()
	_, cfg = do(t, "GET", srv2.URL+"/api/config", "", "")
	st, _ = cfg["streamer"].(map[string]any)
	if st["name"] != "Afonso" || st["avatarUrl"] != "https://cdn.exemplo.com/afonso.png" {
		t.Fatalf("streamer: %v", cfg["streamer"])
	}
}

func request(t *testing.T, method, url string, hdr map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func corsServer(t *testing.T, origins []string) *httptest.Server {
	t.Helper()
	s := newAPI(t)
	s.CORS = NewCORS(origins)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv
}

func TestCORSAllowsOnlyListedOriginsOnDonorRoutes(t *testing.T) {
	const page = "https://doar.exemplo.com"
	srv := corsServer(t, []string{page})

	pre := request(t, "OPTIONS", srv.URL+"/api/charges", map[string]string{
		"Origin": page, "Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "content-type"})
	if pre.StatusCode != http.StatusNoContent || pre.Header.Get("Access-Control-Allow-Origin") != page ||
		pre.Header.Get("Access-Control-Allow-Methods") != "GET, POST" ||
		pre.Header.Get("Access-Control-Allow-Headers") != "Content-Type" || pre.Header.Get("Access-Control-Max-Age") == "" {
		t.Fatalf("preflight: %d %v", pre.StatusCode, pre.Header)
	}
	if pre.Header.Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("no credentials: the donor routes use no cookies")
	}
	for _, path := range []string{"/api/config", "/api/charges/nope"} {
		resp := request(t, "GET", srv.URL+path, map[string]string{"Origin": page})
		if resp.Header.Get("Access-Control-Allow-Origin") != page || resp.Header.Get("Vary") != "Origin" {
			t.Fatalf("%s: %v", path, resp.Header)
		}
	}

	evil := request(t, "OPTIONS", srv.URL+"/api/charges", map[string]string{
		"Origin": "https://golpe.com", "Access-Control-Request-Method": "POST"})
	if evil.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("other origin got CORS: %v", evil.Header)
	}
	if r := request(t, "GET", srv.URL+"/api/config", map[string]string{"Origin": "https://golpe.com"}); r.Header.Get("Access-Control-Allow-Origin") != "" || r.Header.Get("Vary") != "Origin" {
		t.Fatalf("other origin: %v", r.Header)
	}

	for _, path := range []string{"/api/admin/alerts", "/api/admin/alerts/test", "/healthz"} {
		resp := request(t, "OPTIONS", srv.URL+path, map[string]string{"Origin": page, "Access-Control-Request-Method": "POST"})
		if resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("%s must stay same-origin only: %v", path, resp.Header)
		}
	}
	if r := request(t, "GET", srv.URL+"/api/admin/alerts", map[string]string{"Origin": page, "Authorization": "Bearer adm"}); r.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("admin GET got CORS: %v", r.Header)
	}
}

func TestCORSOffByDefault(t *testing.T) {
	srv := corsServer(t, nil)
	resp := request(t, "GET", srv.URL+"/api/config", map[string]string{"Origin": "https://doar.exemplo.com"})
	if resp.Header.Get("Access-Control-Allow-Origin") != "" || resp.Header.Get("Vary") != "" {
		t.Fatalf("empty list means no CORS headers: %v", resp.Header)
	}
	pre := request(t, "OPTIONS", srv.URL+"/api/charges", map[string]string{
		"Origin": "https://doar.exemplo.com", "Access-Control-Request-Method": "POST"})
	if pre.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("preflight with empty list: %v", pre.Header)
	}
}

func TestCORSOriginMatchIgnoresCaseAndTrailingSlash(t *testing.T) {
	c := NewCORS([]string{"https://Doar.Exemplo.com/"})
	if !c.Allowed("https://doar.exemplo.com") || c.Allowed("https://doar.exemplo.com.golpe.com") || c.Allowed("http://doar.exemplo.com") || c.Allowed("null") {
		t.Fatal("origin matching")
	}
}
