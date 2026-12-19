// Package mesh manages mesh.homelabb.cc reverse-proxy entries in the Caddy
// configuration used by the-freezer. It is independent of the Caddy build in
// this repository so it can also be reused by a future web UI.
package mesh

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// MeshDomain is the private DNS zone served by the mesh ingress.
const MeshDomain = "mesh.homelabb.cc"

// NormalizeName turns a service prefix or a full hostname into a full mesh
// hostname. "homeassistant" and "homeassistant.mesh.homelabb.cc" both become
// "homeassistant.mesh.homelabb.cc".
func NormalizeName(name string) (string, error) {
	host := canonicalHost(name)
	if host == "" {
		return "", fmt.Errorf("empty service name")
	}
	if host != MeshDomain && !strings.HasSuffix(host, "."+MeshDomain) {
		host += "." + MeshDomain
	}
	if err := validateHostname(host); err != nil {
		return "", fmt.Errorf("invalid service name %q: %w", name, err)
	}
	return host, nil
}

// canonicalHost lowercases a site address and strips a scheme, path, port and
// trailing dot so names from the Caddyfile and from the command line compare
// equal.
func canonicalHost(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSuffix(s, ".")
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	return s
}

func validateHostname(host string) error {
	if len(host) > 253 {
		return fmt.Errorf("hostname is too long")
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" {
			return fmt.Errorf("hostname has an empty label")
		}
		if len(label) > 63 {
			return fmt.Errorf("label %q is too long", label)
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			ok := c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-'
			if !ok {
				return fmt.Errorf("invalid character %q in %q", c, label)
			}
			if c == '-' && (i == 0 || i == len(label)-1) {
				return fmt.Errorf("label %q starts or ends with a hyphen", label)
			}
		}
	}
	return nil
}

// NormalizeUpstream validates a reverse_proxy dial. A bare host or host:port
// gets an http:// scheme; http:// and https:// URLs are kept as given.
func NormalizeUpstream(upstream string) (string, error) {
	u := strings.TrimSpace(upstream)
	if u == "" {
		return "", fmt.Errorf("empty upstream")
	}
	if strings.Contains(u, "://") {
		parsed, err := url.Parse(u)
		if err != nil {
			return "", fmt.Errorf("invalid upstream %q: %w", upstream, err)
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			return "", fmt.Errorf("invalid upstream %q: scheme must be http or https", upstream)
		}
		if parsed.Host == "" || parsed.Hostname() == "" {
			return "", fmt.Errorf("invalid upstream %q: missing host", upstream)
		}
		if port := parsed.Port(); port != "" {
			if _, err := strconv.Atoi(port); err != nil {
				return "", fmt.Errorf("invalid upstream %q: bad port %q", upstream, port)
			}
		}
		return u, nil
	}
	if strings.ContainsAny(u, "/?#") {
		return "", fmt.Errorf("invalid upstream %q: expected host[:port] or http(s)://host[:port]", upstream)
	}
	parsed, err := url.Parse("http://" + u)
	if err != nil {
		return "", fmt.Errorf("invalid upstream %q: %w", upstream, err)
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", fmt.Errorf("invalid upstream %q: missing host", upstream)
	}
	if port := parsed.Port(); port != "" {
		if _, err := strconv.Atoi(port); err != nil {
			return "", fmt.Errorf("invalid upstream %q: bad port %q", upstream, port)
		}
	}
	return "http://" + u, nil
}
