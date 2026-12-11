package network

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cerera/config"
	"github.com/cerera/internal/service"
)

func adminTestHandler(t *testing.T, sec config.HttpSecConfig) http.HandlerFunc {
	t.Helper()
	registry, err := service.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	ok := func(context.Context, []any) (any, error) { return "ok", nil }
	for _, svc := range []*service.Service{
		service.NewService(service.VAULT_SERVICE_NAME, map[string]service.RPCHandler{"create": ok, "getBalance": ok}),
		service.NewService(service.VALIDATOR_SERVICE_NAME, map[string]service.RPCHandler{"send": ok}),
		service.NewService(service.POOL_SERVICE_NAME, map[string]service.RPCHandler{"removeFromPool": ok}),
	} {
		if err := registry.Register(svc); err != nil {
			t.Fatal(err)
		}
	}
	return HandleRequest(service.WithRegistry(context.Background(), registry), sec)
}

func rpcStatus(t *testing.T, h http.HandlerFunc, method, remoteAddr, token string) (int, string) {
	t.Helper()
	body := `{"jsonrpc":"2.0","method":"` + method + `","params":[],"id":1}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var decoded map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &decoded)
	return rec.Code, rec.Body.String()
}

func TestHandleRequestBlocksAdminMethodsOnPublicUnauthenticatedListener(t *testing.T) {
	sec := config.HttpSecConfig{BindAddr: "0.0.0.0"}
	h := adminTestHandler(t, sec)

	if code, body := rpcStatus(t, h, "cerera.account.getBalance", "198.51.100.10:1234", ""); code != http.StatusOK || !strings.Contains(body, `"result":"ok"`) {
		t.Fatalf("public read RPC must work, got %d %s", code, body)
	}
	for _, method := range []string{"cerera.account.create", "cerera.account.restore", "cerera.transaction.send", "cerera.transaction.create", "cerera.pool.removeFromPool"} {
		code, body := rpcStatus(t, h, method, "198.51.100.10:1234", "")
		if code == http.StatusOK && strings.Contains(body, `"result":"ok"`) {
			t.Fatalf("admin RPC %s must be blocked on unauthenticated public listener, got %d %s", method, code, body)
		}
	}

	if code, body := rpcStatus(t, h, "cerera.account.create", "127.0.0.1:5555", ""); code != http.StatusOK || !strings.Contains(body, `"result":"ok"`) {
		t.Fatalf("loopback client must retain local admin RPC, got %d %s", code, body)
	}

	authed := adminTestHandler(t, config.HttpSecConfig{BindAddr: "0.0.0.0", AuthToken: "secret"})
	if code, body := rpcStatus(t, authed, "cerera.account.create", "198.51.100.10:1234", "secret"); code != http.StatusOK || !strings.Contains(body, `"result":"ok"`) {
		t.Fatalf("bearer-authenticated admin RPC must work, got %d %s", code, body)
	}

	unsafe := adminTestHandler(t, config.HttpSecConfig{BindAddr: "0.0.0.0", AllowUnsafeRPC: true})
	if code, body := rpcStatus(t, unsafe, "cerera.account.create", "198.51.100.10:1234", ""); code != http.StatusOK || !strings.Contains(body, `"result":"ok"`) {
		t.Fatalf("explicit AllowUnsafeRPC must permit admin RPC, got %d %s", code, body)
	}
}
