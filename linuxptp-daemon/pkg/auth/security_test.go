//go:build unittests

package auth

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	testCallbackTimeout             = 2 * time.Second
	testProvisioningCallbackTimeout = time.Second
	testReloadPollInterval          = 25 * time.Millisecond
)

func reloadTestConfig(t *testing.T) *Config {
	t.Helper()
	certPath, keyPath, _ := writeTestCerts(t)
	return &Config{
		ServerConfig: &ServerConfig{
			EnableMTLS: true, EnableOAuth: true,
			CACertPath: certPath, ServerCertPath: certPath, ServerKeyPath: keyPath,
			ServiceAccountToken: writeFile(t, "token", "first"),
		},
		ClientCertPath: certPath, ClientKeyPath: keyPath,
		AllowedCallbackHosts: []string{"127.0.0.1"},
	}
}

func TestLiveTLSReload(t *testing.T) {
	cfg := reloadTestConfig(t)
	cfg.RequiredAudiences = []string{"event-api"}
	if err := os.WriteFile(cfg.ServiceAccountToken, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	security, writer, setupErr := NewSecurity(cfg, testValidator{true}, testCallbackTimeout)
	if setupErr != nil {
		t.Fatal(setupErr)
	}
	old := security.material.current.Load()
	server := httptest.NewUnstartedServer(security.Protect(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	server.TLS = security.TLS
	server.StartTLS()
	defer server.Close()

	callback := writer(server.URL)
	if _, err := callback.Write([]byte("{}")); err != nil {
		t.Fatalf("initial secured request: %v", err)
	}
	replace := func(dst, src string) {
		t.Helper()
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if writeErr := os.WriteFile(dst, data, 0600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	next := reloadTestConfig(t)
	validCA, readErr := os.ReadFile(cfg.CACertPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if err := os.WriteFile(cfg.CACertPath, append(validCA, []byte("-----BEGIN CERTIFICATE-----\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := security.material.reload(); err == nil || security.material.current.Load() != old {
		t.Fatal("accepted a partially valid CA bundle")
	}
	if err := os.WriteFile(cfg.CACertPath, validCA, 0600); err != nil {
		t.Fatal(err)
	}
	replace(cfg.ServerCertPath, next.ServerCertPath)
	if err := security.material.reload(); err == nil {
		t.Fatal("accepted a certificate without its matching key")
	}
	if security.material.current.Load() != old {
		t.Fatal("failed rotation replaced active TLS material")
	}
	if _, err := callback.Write([]byte("{}")); err != nil {
		t.Fatalf("request during incomplete rotation: %v", err)
	}

	replace(cfg.ServerKeyPath, next.ServerKeyPath)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go security.material.watch(ctx)
	deadline := time.Now().Add(2 * tlsReloadInterval)
	for security.material.current.Load() == old && time.Now().Before(deadline) {
		time.Sleep(testReloadPollInterval)
	}
	current := security.material.current.Load()
	if current == old {
		t.Fatal("watcher did not activate rotated TLS material")
	}
	for _, path := range []string{cfg.CACertPath, cfg.ServerCertPath, cfg.ServerKeyPath, cfg.ClientCertPath, cfg.ClientKeyPath} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if current.digests[path] != sha256.Sum256(data) {
			t.Fatalf("snapshot digest does not match rotated TLS material at %s", path)
		}
	}
	if slices.Equal(old.serverLeaf.Raw, current.serverLeaf.Raw) ||
		slices.Equal(old.clientLeaf.Raw, current.clientLeaf.Raw) {
		t.Fatal("rotation did not replace both leaf certificates")
	}
	if _, err := callback.Write([]byte("{}")); err != nil {
		t.Fatalf("secured request after rotation on the original listener and writer: %v", err)
	}
	old.client.CloseIdleConnections()
	if _, err := (&authenticatedWriter{endpoint: server.URL, client: old.client, security: &Security{Config: cfg}}).Write([]byte("{}")); err == nil {
		t.Fatal("old credentials unexpectedly succeeded after rotation")
	}
}

func TestSecurityStartsWithoutOutboundClientIdentity(t *testing.T) {
	cfg := reloadTestConfig(t)
	cfg.RequiredAudiences = []string{"event-api"}
	if err := os.WriteFile(cfg.ServiceAccountToken, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg.ClientCertPath = filepath.Join(dir, "tls.crt")
	cfg.ClientKeyPath = filepath.Join(dir, "tls.key")

	security, writer, err := NewSecurity(cfg, testValidator{true}, testProvisioningCallbackTimeout)
	if err != nil {
		t.Fatalf("start inbound security without callback identity: %v", err)
	}
	snapshot := security.material.current.Load()
	if snapshot == nil || snapshot.server == nil {
		t.Fatal("inbound TLS configuration was not initialized")
	}
	if snapshot.client != nil {
		t.Fatal("outbound client was initialized without its mTLS identity")
	}
	server := httptest.NewUnstartedServer(security.Protect(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	server.TLS = security.TLS
	server.StartTLS()
	defer server.Close()
	callback := writer(server.URL)
	assertCallbackBlocked := func() {
		t.Helper()
		if _, writeErr := callback.Write([]byte("{}")); writeErr == nil ||
			!strings.Contains(writeErr.Error(), "no usable outbound mTLS client identity") {
			t.Fatalf("callback did not fail closed: %v", writeErr)
		}
	}
	assertCallbackBlocked()
	peerConfig := *cfg
	peerConfig.ClientCertPath, peerConfig.ClientKeyPath = cfg.ServerCertPath, cfg.ServerKeyPath
	peer, err := NewAuthenticatedClient(&peerConfig)
	if err != nil {
		t.Fatal(err)
	}
	response, err := peer.Post(server.URL, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("inbound request before provisioning: %v", err)
	}
	response.Body.Close()
	peer.CloseIdleConnections()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("authenticated inbound request returned HTTP %d", response.StatusCode)
	}

	for dst, src := range map[string]string{
		cfg.ClientCertPath: cfg.ServerCertPath,
		cfg.ClientKeyPath:  cfg.ServerKeyPath,
	} {
		data, readErr := os.ReadFile(src)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if writeErr := os.WriteFile(dst, data, 0600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err = security.material.reload(); err != nil {
		t.Fatalf("load provisioned callback identity: %v", err)
	}
	if _, err = callback.Write([]byte("{}")); err != nil {
		t.Fatalf("callback after identity provisioning: %v", err)
	}
	for _, keyContents := range [][]byte{[]byte("invalid"), nil} {
		if keyContents == nil {
			err = os.Remove(cfg.ClientKeyPath)
		} else {
			err = os.WriteFile(cfg.ClientKeyPath, keyContents, 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = security.material.reload(); err != nil {
			t.Fatalf("reload inbound TLS with unusable callback identity: %v", err)
		}
		assertCallbackBlocked()
	}
}

func TestSecuredCallbackTLSAndTokenRotation(t *testing.T) {
	cfg := reloadTestConfig(t)
	security, writer, err := NewSecurity(cfg, testValidator{true}, testCallbackTimeout)
	if err != nil {
		t.Fatal(err)
	}
	received := make(chan string, 2)
	callback := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.VerifiedChains) == 0 {
			t.Error("callback missing verified client certificate")
		}
		received <- r.Header.Get("Authorization")
		w.WriteHeader(204)
	}))
	callback.TLS = security.TLS.Clone()
	callback.TLS.ClientAuth = tls.RequireAndVerifyClientCert
	callback.StartTLS()
	defer callback.Close()
	for _, token := range []string{"first", "rotated"} {
		if writeErr := os.WriteFile(cfg.ServiceAccountToken, []byte(token), 0600); writeErr != nil {
			t.Fatal(writeErr)
		}
		if _, writeErr := writer(callback.URL).Write([]byte(`{}`)); writeErr != nil {
			t.Fatal(writeErr)
		}
		if got := <-received; got != "Bearer "+token {
			t.Fatalf("token header %q", got)
		}
	}
	if _, writeErr := writer("http://example.invalid/callback").Write([]byte(`{}`)); writeErr == nil {
		t.Fatal("allowed plaintext credentials")
	}
	if _, writeErr := writer("https://attacker.example/callback").Write([]byte(`{}`)); writeErr == nil {
		t.Fatal("allowed credentials to an untrusted callback host")
	}
}

type testValidator struct{ accepted bool }

func (v testValidator) ValidateToken(_ context.Context, token string, audiences []string) (*TokenInfo, error) {
	if !v.accepted || token != "test-token" || len(audiences) != 1 || audiences[0] != "event-api" {
		return nil, fmt.Errorf("rejected")
	}
	return &TokenInfo{Username: "consumer"}, nil
}

func TestSecurityFailsClosedOnIncompleteConfiguration(t *testing.T) {
	for _, cfg := range []*Config{nil, {ServerConfig: &ServerConfig{EnableMTLS: true}}, {ServerConfig: &ServerConfig{EnableOAuth: true}}} {
		if _, _, err := NewSecurity(cfg, nil, testCallbackTimeout); err == nil {
			t.Fatal("accepted incomplete security configuration")
		}
	}
}
