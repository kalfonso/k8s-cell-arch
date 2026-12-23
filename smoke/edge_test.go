package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// issue creates a certificate signed by parent (self-signed when parent is nil).
func issue(t *testing.T, tmpl *x509.Certificate, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber = big.NewInt(time.Now().UnixNano())
	tmpl.NotBefore, tmpl.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	if parent == nil {
		parent, parentKey = tmpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

func writePEM(t *testing.T, path, typ string, der []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestEdgeClient runs EdgeClient against a TLS server that requires a client
// certificate and echoes what it received, using a PKI laid out like pki/.
func TestEdgeClient(t *testing.T) {
	pkiDir := t.TempDir()
	ca, caKey := issue(t, &x509.Certificate{Subject: pkix.Name{CommonName: "test CA"}, IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}, nil, nil)
	writePEM(t, filepath.Join(pkiDir, "edge", "ca.crt"), "CERTIFICATE", ca.Raw)

	server, serverKey := issue(t, &x509.Certificate{DNSNames: []string{"*.app.localhost"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, ca, caKey)

	spiffe, _ := url.Parse("spiffe://acme.tenants.app.localhost/user/demo")
	client, clientKey := issue(t, &x509.Certificate{URIs: []*url.URL{spiffe},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, ca, caKey)
	users := filepath.Join(pkiDir, "tenants", "acme", "users")
	writePEM(t, filepath.Join(users, "demo.crt"), "CERTIFICATE", client.Raw)
	keyDER, err := x509.MarshalPKCS8PrivateKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	writePEM(t, filepath.Join(users, "demo.key"), "PRIVATE KEY", keyDER)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer := ""
		if len(r.TLS.PeerCertificates) > 0 {
			peer = r.TLS.PeerCertificates[0].URIs[0].String()
		}
		w.Header().Set("X-Cell-ID", "dedicated-acme")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"host": r.Host, "proto": r.Proto, "peer": peer, "underscore": r.Header.Get("x_tenant_id"),
		})
	}))
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{server.Raw}, PrivateKey: serverKey}},
		ClientAuth:   tls.VerifyClientCertIfGiven,
		ClientCAs:    roots,
		NextProtos:   []string{"h2", "http/1.1"},
	}
	srv.StartTLS()
	defer srv.Close()

	edge := &EdgeClient{Addr: srv.Listener.Addr().String(), BaseDomain: "app.localhost", Port: "8443",
		PKIDir: pkiDir, User: "demo", Timeout: 5 * time.Second}
	ctx := context.Background()

	t.Run("own certificate, HTTP/2", func(t *testing.T) {
		resp, err := edge.Do(ctx, Request{CertTenant: "acme", HostTenant: "acme"})
		if err != nil {
			t.Fatal(err)
		}
		if resp.Status != 200 || resp.Cell != "dedicated-acme" {
			t.Errorf("status %d cell %q", resp.Status, resp.Cell)
		}
		for field, want := range map[string]string{
			"host":  "acme.app.localhost:8443",
			"proto": "HTTP/2.0",
			"peer":  "spiffe://acme.tenants.app.localhost/user/demo",
		} {
			if got := resp.str(field); got != want {
				t.Errorf("%s = %q, want %q", field, got, want)
			}
		}
		if resp.TLS == nil || resp.TLS.Version != tls.VersionTLS13 {
			t.Errorf("TLS state %+v, want TLS 1.3", resp.TLS)
		}
	})

	t.Run("no certificate, HTTP/1.1, raw header name", func(t *testing.T) {
		resp, err := edge.Do(ctx, Request{HostTenant: "acme", HTTP1: true,
			Header: http.Header{"x_tenant_id": {"other"}}})
		if err != nil {
			t.Fatal(err)
		}
		if got := resp.str("peer"); got != "" {
			t.Errorf("peer = %q, want no client certificate", got)
		}
		if got := resp.str("proto"); got != "HTTP/1.1" {
			t.Errorf("proto = %q, want HTTP/1.1", got)
		}
		if got := resp.str("underscore"); got != "other" {
			t.Errorf("x_tenant_id = %q, want it sent unchanged", got)
		}
	})

	t.Run("missing certificate file", func(t *testing.T) {
		if _, err := edge.Do(ctx, Request{CertTenant: "nobody", HostTenant: "acme"}); err == nil {
			t.Fatal("want an error for a tenant without a certificate")
		}
	})
}
