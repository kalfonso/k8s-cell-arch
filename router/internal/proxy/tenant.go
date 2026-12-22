package proxy

import (
	"net"
	"net/http"
	"regexp"
	"strings"
)

// tenantIDPattern matches a single DNS label; the same rule is enforced by a
// CHECK constraint in the database and doubles as the Kubernetes namespace name.
var tenantIDPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidTenantID reports whether id is a well-formed tenant ID.
func ValidTenantID(id string) bool { return tenantIDPattern.MatchString(id) }

// TenantResolver extracts the tenant ID from a request.
type TenantResolver struct {
	BaseDomain  string // e.g. "app.localhost"
	Header      string // e.g. "X-Tenant-ID"
	TrustHeader bool   // honour Header from the client
}

// Resolve returns the tenant ID and true, or "" and false if the request does
// not identify a tenant. Order: trusted header first, then the Host subdomain.
//
//	acme.app.localhost        -> "acme"
//	acme.app.localhost:8080   -> "acme"
//	x.acme.app.localhost      -> not a tenant (only one label is allowed)
func (tr TenantResolver) Resolve(r *http.Request) (string, bool) {
	if tr.TrustHeader && tr.Header != "" {
		if v := strings.ToLower(strings.TrimSpace(r.Header.Get(tr.Header))); v != "" {
			return v, ValidTenantID(v)
		}
	}

	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")

	suffix := "." + tr.BaseDomain
	if !strings.HasSuffix(host, suffix) {
		return "", false
	}
	sub := strings.TrimSuffix(host, suffix)
	if sub == "" || strings.Contains(sub, ".") || !ValidTenantID(sub) {
		return "", false
	}
	return sub, true
}
