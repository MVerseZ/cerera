package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRPCCallSendsBearerToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			t.Errorf("missing bearer token, got %q", r.Header.Get("Authorization"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "result": 7, "id": 1})
	}))
	defer srv.Close()

	prev := authToken
	authToken = "secret-token"
	defer func() { authToken = prev }()

	raw, err := rpcCall(srv.URL, "cerera.chain.height", []any{})
	if err != nil || string(raw) != "7" {
		t.Fatalf("rpcCall = %s, %v", raw, err)
	}
}
