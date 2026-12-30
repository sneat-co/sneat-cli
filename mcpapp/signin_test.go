package mcpapp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHostedSignInAsset(t *testing.T) {
	config := fixture()
	mux := http.NewServeMux()
	config.Register(func(method, path string, handler http.HandlerFunc) {
		mux.HandleFunc(method+" "+path, handler)
	})
	get := func(host, path, secret string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://"+host+path, nil)
		r.Header.Set("X-Forwarded-Host", host)
		r.Header.Set(originHeader, secret)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	asset := get("auth.sneat.co", "/mcp/sign-in.js", fakeOrigin)
	if asset.Code != http.StatusOK || asset.Header().Get("Content-Type") != "text/javascript; charset=utf-8" ||
		asset.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(asset.Body.String(), "sneat-sign-in") {
		t.Fatal("expected a same-origin JavaScript sign-in entry")
	}
	if get("mcp.sneat.app", "/mcp/sign-in.js", fakeOrigin).Code != http.StatusNotFound ||
		get("auth.sneat.co", "/mcp/sign-in.js", "").Code != http.StatusNotFound {
		t.Fatal("sign-in asset bypasses the authorization host boundary")
	}

	integrity := "sha256-" + scriptDigest(asset.Body.String())
	for _, path := range []string{"/mcp/authorize", "/mcp/connections"} {
		page := get("auth.sneat.co", path, fakeOrigin)
		csp := page.Header().Get("Content-Security-Policy")
		if page.Code != http.StatusOK || page.Header().Get("X-Frame-Options") != "DENY" ||
			!strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "'"+integrity+"'") ||
			!strings.Contains(page.Body.String(), `src="/mcp/sign-in.js" integrity="`+integrity+`"`) {
			t.Fatalf("%s: expected the browser entry pinned in markup and in the page Content Security Policy", path)
		}
	}
}
