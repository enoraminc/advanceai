package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// allowedMethods is the set of HTTP methods allowed for tool execution webhooks.
var allowedMethods = map[string]bool{
	http.MethodGet:  true,
	http.MethodPost: true,
	http.MethodPut:  true,
}

// blockedHeaders are headers that tools are not allowed to set (case-insensitive).
var blockedHeaders = map[string]bool{
	"host":   true,
	"cookie": true,
}

// maxReply is the largest reply a tool endpoint may send.
const maxReply = 1 << 20

// newToolClient returns an HTTP client that refuses to connect to the ranges
// in specialRanges. The check sees the address actually dialed, after DNS.
// Redirects are not followed: headers and input are meant for one endpoint.
func newToolClient(allowLocalhost bool) *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			host, _, _ = strings.Cut(host, "%") // IPv6 zone
			ip := net.ParseIP(host)
			if ip == nil || (isPrivateIP(ip) && !(allowLocalhost && ip.IsLoopback())) {
				return fmt.Errorf("connection to %s blocked: private or internal address", host)
			}
			return nil
		},
	}
	return &http.Client{
		Transport: &http.Transport{
			DialContext:         dialer.DialContext,
			MaxIdleConns:        50,
			MaxIdleConnsPerHost: 5,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var (
	publicClient    = newToolClient(false)
	localhostClient = newToolClient(true)
)

// HTTPExecutor executes a tool by sending its input to a configured endpoint.
type HTTPExecutor struct {
	Endpoint       string            `json:"endpoint"`
	Method         string            `json:"method"`
	Headers        map[string]string `json:"headers"`
	TimeoutSeconds int               `json:"timeout_seconds"`

	// AllowLocalhost permits plain HTTP to the local machine, for development
	// and tests. It cannot be set from a declaration, only from Go code.
	AllowLocalhost bool `json:"-"`
}

// parseEndpoint accepts HTTPS URLs and, with allowLocalhost, plain HTTP to the
// local machine. Its errors leave the URL out, because it may hold a secret.
func parseEndpoint(rawURL string, allowLocalhost bool) (*url.URL, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, errors.New("the endpoint is not a valid URL")
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("the endpoint has no host")
	}
	switch u.Scheme {
	case "https":
		return u, nil
	case "http":
		if allowLocalhost && (host == "localhost" || host == "127.0.0.1" || host == "::1") {
			return u, nil
		}
		return nil, errors.New("plain HTTP endpoints are not allowed, use HTTPS")
	default:
		return nil, fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
}

// specialRanges are the addresses that are not ordinary public hosts, from the
// IANA special-purpose registries, plus multicast. The NAT64 and 6to4 prefixes
// are listed because they can carry any IPv4 address, private ones included.
var specialRanges = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
		"::/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "100:0:0:1::/64", "2001::/23",
		"2001:db8::/32", "2002::/16", "3fff::/20", "5f00::/16", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// isPrivateIP reports whether ip is in one of specialRanges.
func isPrivateIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	for _, p := range specialRanges {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// Execute sends input as JSON to the endpoint and returns the reply, wrapped as
// {"result": text} if it is not JSON. Any status outside 2xx is an error.
func (e *HTTPExecutor) Execute(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	endpoint, err := parseEndpoint(e.Endpoint, e.AllowLocalhost)
	if err != nil {
		return nil, err
	}

	method := strings.ToUpper(e.Method)
	if method == "" {
		method = http.MethodPost
	}
	if !allowedMethods[method] {
		return nil, fmt.Errorf("HTTP method %q is not allowed (use GET, POST, or PUT)", method)
	}

	timeout := time.Duration(e.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, min(timeout, 120*time.Second))
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), bytes.NewReader(input))
	if err != nil {
		return nil, errors.New("the endpoint is not a valid URL")
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range e.Headers {
		if !blockedHeaders[strings.ToLower(k)] {
			req.Header.Set(k, v)
		}
	}

	client := publicClient
	if e.AllowLocalhost {
		client = localhostClient
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error // its text includes the full URL
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("request to %s failed: %w", endpoint.Hostname(), err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s answered with status %d: %s", endpoint.Hostname(), resp.StatusCode, body[:min(len(body), 500)])
	}
	if len(body) > maxReply {
		return nil, fmt.Errorf("the reply is larger than %d bytes", maxReply)
	}
	if json.Valid(body) {
		return body, nil
	}
	return json.Marshal(map[string]string{"result": string(body)})
}
