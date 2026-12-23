package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// EdgeClient sends requests to the Envoy edge the way a tenant client would:
// TLS 1.3 to https://<tenant>.<BaseDomain>/, presenting a tenant's demo client
// certificate from the PKI directory. Every connection is dialled to Addr
// whatever the URL host is (like curl --connect-to), so no DNS entry is needed.
type EdgeClient struct {
	Addr       string // edge host:port, e.g. 127.0.0.1:8443
	BaseDomain string // e.g. app.localhost
	Port       string // port in the request URL, e.g. 8443
	PKIDir     string // layout written by tools/pki.sh
	User       string // demo user whose certificate to present
	Timeout    time.Duration
	roots      *x509.CertPool
}

// Request describes one call through the edge.
type Request struct {
	CertTenant string      // whose client certificate to present; "" = none
	HostTenant string      // tenant in the Host
	Header     http.Header // extra headers, set as given (not canonicalised)
	HTTP1      bool        // force HTTP/1.1 (Envoy answers 400 instead of resetting an HTTP/2 stream)
}

// Response is what the edge (or the tenant app behind it) answered.
type Response struct {
	Status int
	Cell   string         // X-Cell-ID response header set by the router
	JSON   map[string]any // decoded body, nil if it was not a JSON object
	TLS    *tls.ConnectionState
}

func (c *EdgeClient) loadRoots() error {
	if c.roots != nil {
		return nil
	}
	pem, err := os.ReadFile(filepath.Join(c.PKIDir, "edge", "ca.crt"))
	if err != nil {
		return fmt.Errorf("edge CA: %w (run make pki)", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return fmt.Errorf("edge CA: no certificate in %s", filepath.Join(c.PKIDir, "edge", "ca.crt"))
	}
	c.roots = pool
	return nil
}

// certificate loads a tenant's demo client certificate. ML-DSA keys must be
// seed-only PKCS#8, which is what tools/pki.sh writes.
func (c *EdgeClient) certificate(tenant string) (tls.Certificate, error) {
	dir := filepath.Join(c.PKIDir, "tenants", tenant, "users")
	crt, key := filepath.Join(dir, c.User+".crt"), filepath.Join(dir, c.User+".key")
	cert, err := tls.LoadX509KeyPair(crt, key)
	if err != nil {
		return cert, fmt.Errorf("client certificate for %s: %w (scripts/pki.sh user %s %s)", tenant, err, tenant, c.User)
	}
	return cert, nil
}

// Do sends GET / for r. A transport error (for example the edge refusing the
// TLS handshake) is returned as the error.
func (c *EdgeClient) Do(ctx context.Context, r Request) (*Response, error) {
	if err := c.loadRoots(); err != nil {
		return nil, err
	}
	cfg := &tls.Config{RootCAs: c.roots, MinVersion: tls.VersionTLS13}
	if r.CertTenant != "" {
		cert, err := c.certificate(r.CertTenant)
		if err != nil {
			return nil, err
		}
		cfg.Certificates = []tls.Certificate{cert}
	}

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	if !r.HTTP1 {
		protocols.SetHTTP2(true)
	}
	dialer := &net.Dialer{Timeout: c.Timeout}
	tr := &http.Transport{
		TLSClientConfig:   cfg,
		Protocols:         protocols,
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, c.Addr)
		},
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: c.Timeout}

	url := fmt.Sprintf("https://%s.%s:%s/", r.HostTenant, c.BaseDomain, c.Port)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, vs := range r.Header {
		req.Header[k] = vs // keep names like x_tenant_id exactly as written
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	out := &Response{Status: resp.StatusCode, Cell: resp.Header.Get("X-Cell-ID"), TLS: resp.TLS}
	_ = json.Unmarshal(body, &out.JSON) // not every answer is JSON
	return out, nil
}

// str returns the JSON field as a string, or "" if missing or not a string.
func (r *Response) str(field string) string {
	if r == nil {
		return ""
	}
	s, _ := r.JSON[field].(string)
	return s
}

// describeTLS summarises the negotiated parameters, e.g.
// "TLS 1.3, key exchange X25519MLKEM768, edge certificate ML-DSA-65".
func describeTLS(cs *tls.ConnectionState) string {
	if cs == nil {
		return "-"
	}
	s := fmt.Sprintf("%s, key exchange %s", tls.VersionName(cs.Version), cs.CurveID)
	if len(cs.PeerCertificates) > 0 {
		s += ", edge certificate " + cs.PeerCertificates[0].SignatureAlgorithm.String()
	}
	return s
}
