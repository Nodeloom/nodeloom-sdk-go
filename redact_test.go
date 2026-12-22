package nodeloom

import (
	"bytes"
	"fmt"
	"log"
	"strings"
	"sync"
	"testing"
)

// captureLog sends the standard logger to a buffer for the rest of the test.
func captureLog(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return buf
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

var formatVerbs = []string{"%v", "%+v", "%#v", "%s", "%q", "%d", "%x", "%T"}

func assertNoSecret(t *testing.T, what string, value any, secret string) {
	t.Helper()
	for _, verb := range formatVerbs {
		if out := fmt.Sprintf(verb, value); strings.Contains(out, secret) {
			t.Errorf("%s printed with %s leaks the secret: %s", what, verb, out)
		}
	}
	if out := fmt.Sprint(value); strings.Contains(out, secret) {
		t.Errorf("%s printed with Sprint leaks the secret: %s", what, out)
	}
	if out := fmt.Sprintf("%+v", []any{value}); strings.Contains(out, secret) {
		t.Errorf("%s inside a slice leaks the secret: %s", what, out)
	}
}

const (
	testAPIKey = "sdk_SECRETkeyMaterial123456"
	testPass   = "nlp_SECRETpassMaterial123456"
)

func TestConfig_FormattingMasksAPIKey(t *testing.T) {
	cfg := defaultConfig(testAPIKey)
	cfg.Endpoint = "https://nodeloom.example"
	assertNoSecret(t, "Config value", cfg, "SECRET")
	assertNoSecret(t, "*Config", &cfg, "SECRET")

	out := fmt.Sprintf("%+v", cfg)
	if !strings.Contains(out, "sdk_***") || !strings.Contains(out, "https://nodeloom.example") {
		t.Errorf("Config output should keep the endpoint and the key prefix, got %s", out)
	}
	if got := fmt.Sprintf("%#v", cfg); !strings.HasPrefix(got, "nodeloom.Config{") {
		t.Errorf("unexpected GoString: %s", got)
	}
}

func TestClient_FormattingMasksAPIKey(t *testing.T) {
	c := New(testAPIKey, WithEndpoint("http://127.0.0.1:1"), WithControlPollInterval(0))
	defer c.Close()
	assertNoSecret(t, "*Client", c, "SECRET")
	assertNoSecret(t, "*ApiClient", c.Api(), "SECRET")
	assertNoSecret(t, "ApiClient", *c.Api(), "SECRET")
	assertNoSecret(t, "*transport", c.proc.transport, "SECRET")
	assertNoSecret(t, "transport", *c.proc.transport, "SECRET")

	var nilClient *Client
	if got := fmt.Sprintf("%v", nilClient); got != "<nil>" {
		t.Errorf("nil client printed as %q", got)
	}
}

func TestPassClient_FormattingMasksPass(t *testing.T) {
	p, err := NewPassClient(testPass, "https://nodeloom.example")
	if err != nil {
		t.Fatal(err)
	}
	assertNoSecret(t, "*PassClient", p, "SECRET")
	assertNoSecret(t, "PassClient", *p, "SECRET")
	if out := fmt.Sprintf("%+v", p); !strings.Contains(out, "nlp_***") {
		t.Errorf("PassClient output should keep the pass prefix, got %s", out)
	}
}

func TestMaskSecret(t *testing.T) {
	cases := map[string]string{
		"":                  "",
		"sdk_abcdef":        "sdk_***",
		"nlp_abcdef":        "nlp_***",
		"no-prefix-here":    "***",
		"_leading":          "***",
		"averylongprefix_x": "***",
	}
	for in, want := range cases {
		if got := maskSecret(in); got != want {
			t.Errorf("maskSecret(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInsecureEndpoint(t *testing.T) {
	cases := map[string]bool{
		"https://api.nodeloom.io":        false,
		"HTTPS://api.nodeloom.io":        false,
		"http://localhost:8080":          false,
		"http://LOCALHOST":               false,
		"http://app.localhost:3000":      false,
		"http://127.0.0.1:8080":          false,
		"http://127.0.0.2":               false,
		"http://[::1]:8080":              false,
		"http://api.nodeloom.io":         true,
		"http://localhost.evil.example":  true,
		"http://evil.example/localhost":  true,
		"http://127.0.0.1.evil.example":  true,
		"http://evil.example?127.0.0.1":  true,
		"http://localhost@evil.example":  true,
		"http://notlocalhost":            true,
		"api.nodeloom.io":                true,
		"ftp://localhost.evil.example/x": true,
		"http://[::ffff:8.8.8.8]:80":     true,
	}
	for endpoint, want := range cases {
		if got := insecureEndpoint(endpoint); got != want {
			t.Errorf("insecureEndpoint(%q) = %v, want %v", endpoint, got, want)
		}
	}
}

func TestWithEndpoint_WarnsOnlyForNonLoopbackHTTP(t *testing.T) {
	buf := captureLog(t)
	cfg := defaultConfig("k")
	WithEndpoint("http://localhost:8080")(&cfg)
	WithEndpoint("https://api.nodeloom.io")(&cfg)
	if buf.String() != "" {
		t.Fatalf("unexpected warning: %s", buf.String())
	}
	WithEndpoint("http://localhost.evil.example")(&cfg)
	if !strings.Contains(buf.String(), "does not use HTTPS") {
		t.Errorf("expected a plain-http warning, got %q", buf.String())
	}
}

func TestNewPassClient_WarnsOnPlainHTTP(t *testing.T) {
	buf := captureLog(t)
	if _, err := NewPassClient("nlp_x", "http://127.0.0.1:9"); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "" {
		t.Fatalf("loopback endpoint should not warn, got %q", buf.String())
	}

	t.Setenv("NODELOOM_ENDPOINT", "http://user:hunter2@nodeloom.example")
	if _, err := NewPassClient(testPass, ""); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "does not use HTTPS") || !strings.Contains(out, "nodeloom.example") {
		t.Errorf("expected a plain-http warning for the pass, got %q", out)
	}
	if strings.Contains(out, "hunter2") || strings.Contains(out, "SECRET") {
		t.Errorf("warning leaks a secret: %q", out)
	}
}

func TestQueue_LogsOnlyASampleOfDrops(t *testing.T) {
	buf := captureLog(t)
	q := newQueue(1)
	q.enqueue(&TelemetryEvent{Type: EventTypeEvent})
	for i := 0; i < 2500; i++ {
		q.enqueue(&TelemetryEvent{Type: EventTypeEvent})
	}
	if got := q.droppedCount(); got != 2500 {
		t.Errorf("expected 2500 drops, got %d", got)
	}
	// First drop, then the 1000th and 2000th.
	if lines := strings.Count(buf.String(), "queue full"); lines != 3 {
		t.Errorf("expected 3 log lines for 2500 drops, got %d:\n%s", lines, buf.String())
	}
}

func TestClient_TraceWarnsOncePerAgentWhenHalted(t *testing.T) {
	c := New("sdk_test", WithEndpoint("http://127.0.0.1:1"), WithControlPollInterval(0))
	defer c.Close()
	buf := captureLog(t)

	c.registry.Update(&AgentControlPayload{AgentName: "a", Halted: true, HaltSource: HaltSourceAgent, Revision: 1})
	c.registry.Update(&AgentControlPayload{AgentName: "b", Halted: true, HaltSource: HaltSourceAgent, Revision: 1})
	for i := 0; i < 3; i++ {
		if tr := c.Trace("a"); !tr.IsHalted() {
			t.Fatal("expected a halted trace")
		}
	}
	c.Trace("b")
	if got := strings.Count(buf.String(), "halted trace"); got != 2 {
		t.Fatalf("expected one warning per agent (2), got %d:\n%s", got, buf.String())
	}

	// Resume, trace normally, stop again: the warning comes back once.
	c.registry.Update(&AgentControlPayload{AgentName: "a", Halted: false, HaltSource: HaltSourceNone, Revision: 2})
	if tr := c.Trace("a"); tr.IsHalted() {
		t.Fatal("expected a normal trace after resume")
	}
	c.registry.Update(&AgentControlPayload{AgentName: "a", Halted: true, HaltSource: HaltSourceAgent, Revision: 3})
	c.Trace("a")
	c.Trace("a")
	if got := strings.Count(buf.String(), "halted trace"); got != 3 {
		t.Errorf("expected a new warning after a second stop (3 total), got %d:\n%s", got, buf.String())
	}
}
