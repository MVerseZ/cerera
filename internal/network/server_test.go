package network

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cerera/config"
)

func generateTestCert(t *testing.T) (certPath, keyPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyBytes, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath = filepath.Join(dir, "server.crt")
	keyPath = filepath.Join(dir, "server.key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func TestBuildHTTPServerTimeouts(t *testing.T) {
	certPath, keyPath := generateTestCert(t)
	cfg := &config.Config{}
	cfg.SEC.HTTP.TLS = true
	cfg.SEC.HTTP.TLSCert = certPath
	cfg.SEC.HTTP.TLSKey = keyPath

	server, listener, err := buildHTTPServer(cfg, http.NewServeMux(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	if server.ReadHeaderTimeout != 5*time.Second {
		t.Errorf("ReadHeaderTimeout = %v", server.ReadHeaderTimeout)
	}
	if server.ReadTimeout != 30*time.Second {
		t.Errorf("ReadTimeout = %v", server.ReadTimeout)
	}
	if server.WriteTimeout != 30*time.Second {
		t.Errorf("WriteTimeout = %v", server.WriteTimeout)
	}
	if server.MaxHeaderBytes != 1<<16 {
		t.Errorf("MaxHeaderBytes = %d", server.MaxHeaderBytes)
	}
	if server.TLSConfig == nil {
		t.Fatal("TLSConfig is nil")
	}
	if server.TLSConfig.MinVersion != tls.VersionTLS12 {
		t.Errorf("TLS min version = %#x, want TLS 1.2", server.TLSConfig.MinVersion)
	}
}

func TestBuildHTTPServerMalformedCert(t *testing.T) {
	cfg := &config.Config{}
	cfg.SEC.HTTP.TLS = true
	cfg.SEC.HTTP.TLSCert = filepath.Join(t.TempDir(), "missing.crt")
	cfg.SEC.HTTP.TLSKey = filepath.Join(t.TempDir(), "missing.key")

	server, _, err := buildHTTPServer(cfg, http.NewServeMux(), 0)
	if err == nil {
		t.Fatal("expected certificate error")
	}
	if server != nil {
		t.Fatal("server must be nil on error")
	}
}

func TestMaxHeaderBytes(t *testing.T) {
	cfg := &config.Config{}
	server, listener, err := buildHTTPServer(cfg, http.NewServeMux(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() { _ = server.Serve(listener) }()

	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: x\r\nX-Big: %s\r\n\r\n", strings.Repeat("a", 70<<10)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		// The server may also just close the connection on header overflow.
		t.Logf("connection closed by server: %v", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Fatalf("status = %d, want 431", resp.StatusCode)
	}
}
