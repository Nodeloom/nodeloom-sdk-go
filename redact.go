package nodeloom

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"strings"
)

// maskSecret hides an API key or pass so it can be printed safely. Only the
// type prefix (for example "sdk_" or "nlp_") is kept, never the secret part.
func maskSecret(secret string) string {
	if secret == "" {
		return ""
	}
	if i := strings.IndexByte(secret, '_'); i > 0 && i <= 8 {
		return secret[:i+1] + "***"
	}
	return "***"
}

// writeRedacted implements fmt.Formatter for types that hold a secret. Every
// verb prints the masked text, so %v, %+v, %#v and %s can never leak the
// secret, whatever the flags.
func writeRedacted(f fmt.State, verb rune, text, goText string) {
	switch verb {
	case 'v':
		if f.Flag('#') {
			_, _ = io.WriteString(f, goText)
			return
		}
		_, _ = io.WriteString(f, text)
	case 's':
		_, _ = io.WriteString(f, text)
	case 'q':
		_, _ = fmt.Fprintf(f, "%q", text)
	default:
		_, _ = fmt.Fprintf(f, "%%!%c(%s)", verb, text)
	}
}

// isLoopbackHost reports whether a URL host is this machine: localhost,
// *.localhost, or a loopback IP such as 127.0.0.1 or ::1.
func isLoopbackHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// insecureEndpoint reports whether credentials sent to endpoint could travel
// in plain text: anything that is not https, except a loopback host.
func insecureEndpoint(endpoint string) bool {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Scheme == "" {
		return true
	}
	if strings.EqualFold(u.Scheme, "https") {
		return false
	}
	return !isLoopbackHost(u.Hostname())
}

// warnIfInsecure logs a warning when what (an API key or a pass) would be sent
// to endpoint without HTTPS.
func warnIfInsecure(endpoint, what string) {
	if insecureEndpoint(endpoint) {
		log.Printf("[nodeloom] WARNING: endpoint '%s' does not use HTTPS. %s will be sent in plaintext.", redactURL(endpoint), what)
	}
}

// redactURL drops any user:password part of an endpoint before it is logged.
func redactURL(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.User == nil {
		return endpoint
	}
	u.User = nil
	return u.String()
}

// String describes the client without its API key.
func (c *Client) String() string {
	if c == nil {
		return "<nil>"
	}
	return fmt.Sprintf("nodeloom.Client{%s}", c.config.String())
}

// GoString is used by %#v. The API key is masked.
func (c *Client) GoString() string {
	if c == nil {
		return "(*nodeloom.Client)(nil)"
	}
	return fmt.Sprintf("&nodeloom.Client{config:%s}", c.config.GoString())
}

// Format implements fmt.Formatter so that no verb prints the API key.
func (c *Client) Format(f fmt.State, verb rune) {
	writeRedacted(f, verb, c.String(), c.GoString())
}

// String describes the API client without its API key.
func (a ApiClient) String() string {
	return fmt.Sprintf("nodeloom.ApiClient{Endpoint:%s, APIKey:%s}", a.endpoint, maskSecret(a.apiKey))
}

// GoString is used by %#v. The API key is masked.
func (a ApiClient) GoString() string {
	return fmt.Sprintf("nodeloom.ApiClient{endpoint:%q, apiKey:%q}", a.endpoint, maskSecret(a.apiKey))
}

// Format implements fmt.Formatter so that no verb prints the API key.
func (a ApiClient) Format(f fmt.State, verb rune) {
	writeRedacted(f, verb, a.String(), a.GoString())
}

// String describes the pass client without its pass.
func (p PassClient) String() string {
	return fmt.Sprintf("nodeloom.PassClient{URL:%s, Token:%s}", p.url, maskSecret(p.token))
}

// GoString is used by %#v. The pass is masked.
func (p PassClient) GoString() string {
	return fmt.Sprintf("nodeloom.PassClient{url:%q, token:%q}", p.url, maskSecret(p.token))
}

// Format implements fmt.Formatter so that no verb prints the pass.
func (p PassClient) Format(f fmt.State, verb rune) {
	writeRedacted(f, verb, p.String(), p.GoString())
}

func (t transport) String() string {
	return fmt.Sprintf("nodeloom.transport{endpoint:%s, apiKey:%s, maxRetries:%d}", t.endpoint, maskSecret(t.apiKey), t.maxRetries)
}

func (t transport) GoString() string {
	return fmt.Sprintf("nodeloom.transport{endpoint:%q, apiKey:%q, maxRetries:%d}", t.endpoint, maskSecret(t.apiKey), t.maxRetries)
}

func (t transport) Format(f fmt.State, verb rune) {
	writeRedacted(f, verb, t.String(), t.GoString())
}
