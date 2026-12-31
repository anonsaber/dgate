package dgate

import (
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLayer2ClientUsesSSLCertFile(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"answers":{}}`))
	}))
	defer server.Close()

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	certPath := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatalf("write cert file: %v", err)
	}
	t.Setenv("SSL_CERT_FILE", certPath)

	payload := decisionRequest{Model: "test-model"}
	if _, err := callDecisionsAPI(server.URL, "test-key", payload, 5*time.Second); err != nil {
		t.Fatalf("callDecisionsAPI with SSL_CERT_FILE failed: %v", err)
	}
}

func TestLayer2ClientRejectsBadSSLCertFile(t *testing.T) {
	payload := decisionRequest{Model: "test-model"}

	t.Setenv("SSL_CERT_FILE", filepath.Join(t.TempDir(), "missing.pem"))
	if _, err := callDecisionsAPI("https://example.invalid", "test-key", payload, time.Second); err == nil || !strings.Contains(err.Error(), "SSL_CERT_FILE") {
		t.Fatalf("missing SSL_CERT_FILE: got err %v, want explicit SSL_CERT_FILE error", err)
	}

	badPath := filepath.Join(t.TempDir(), "bad.pem")
	if err := os.WriteFile(badPath, []byte("not a pem bundle\n"), 0o600); err != nil {
		t.Fatalf("write bad cert file: %v", err)
	}
	t.Setenv("SSL_CERT_FILE", badPath)
	if _, err := callDecisionsAPI("https://example.invalid", "test-key", payload, time.Second); err == nil || !strings.Contains(err.Error(), "no valid PEM") {
		t.Fatalf("invalid SSL_CERT_FILE: got err %v, want no-valid-PEM error", err)
	}
}

func TestIsDarwinSandboxTrustError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"sandbox trustd block", errors.New("tls: failed to verify certificate: x509: OSStatus -26276"), true},
		{"unknown authority", errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority"), false},
		{"expired", errors.New("tls: failed to verify certificate: x509: certificate has expired or is not yet valid"), false},
		{"hostname mismatch", errors.New("tls: failed to verify certificate: x509: certificate is valid for example.com, not api.example.com"), false},
		{"other OSStatus", errors.New("x509: OSStatus -25291"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		if got := isDarwinSandboxTrustError(tc.err); got != tc.want {
			t.Errorf("%s: isDarwinSandboxTrustError(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}
}
