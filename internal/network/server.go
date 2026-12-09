package network

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/cerera/config"
	"github.com/cerera/internal/logger"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var httpLogger = logger.Named("http")

func SetUpHttp(ctx context.Context, cfg *config.Config, port int) error {
	if cfg == nil {
		return fmt.Errorf("HTTP config is nil")
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	rpcHandler := http.Handler(HandleRequest(ctx, cfg.SEC.HTTP))
	wsHandler := http.Handler(HandleWebSockerRequest(ctx, cfg.SEC.HTTP))
	if limit := rateLimitMiddleware(ctx, cfg.SEC.HTTP); limit != nil {
		rpcHandler = limit(rpcHandler)
		wsHandler = limit(wsHandler)
	}
	mux.Handle("/ws", wsHandler)
	mux.Handle("/", rpcHandler)

	server, listener, err := buildHTTPServer(cfg, mux, port)
	if err != nil {
		return err
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			httpLogger.Errorw("HTTP server graceful shutdown failed", "err", err)
			_ = server.Close()
		}
	}()
	go func() {
		var serveErr error
		if server.TLSConfig != nil {
			serveErr = server.ServeTLS(listener, "", "")
		} else {
			serveErr = server.Serve(listener)
		}
		if serveErr != nil && serveErr != http.ErrServerClosed {
			httpLogger.Errorw("HTTP server stopped unexpectedly", "err", serveErr)
		}
	}()
	httpLogger.Infow("HTTP server started", "port", port, "tls", server.TLSConfig != nil)
	return nil
}

// buildHTTPServer binds the listener and assembles the http.Server with the
// hardening timeouts. Callers own closing the listener on error paths where
// the server is not returned.
func buildHTTPServer(cfg *config.Config, mux *http.ServeMux, port int) (*http.Server, net.Listener, error) {
	listener, err := net.Listen("tcp", net.JoinHostPort(cfg.SEC.HTTP.BindAddr, strconv.Itoa(port)))
	if err != nil {
		return nil, nil, fmt.Errorf("listen for HTTP RPC on port %d: %w (stop other cerera.exe or use --http=<other port>)", port, err)
	}
	server := &http.Server{
		Handler: mux,
		// ReadHeaderTimeout bounds slowloris-style header dribbling;
		// ReadTimeout bounds the whole request including the body.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		// WriteTimeout caps response writing. It does not apply to WebSocket
		// connections: after the Upgrade hijack the server no longer owns the
		// connection, so long-lived /ws sessions are unaffected.
		WriteTimeout:   30 * time.Second,
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 1 << 16, // 64 KiB
	}
	if cfg.SEC.HTTP.TLS {
		certPath := cfg.SEC.HTTP.TLSCert
		if certPath == "" {
			certPath = "./server.crt"
		}
		keyPath := cfg.SEC.HTTP.TLSKey
		if keyPath == "" {
			keyPath = "./server.key"
		}
		cert, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			_ = listener.Close()
			return nil, nil, fmt.Errorf("load HTTPS certificate: %w", err)
		}
		server.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	}
	return server, listener, nil
}
