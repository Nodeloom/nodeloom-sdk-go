package nodeloom

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestApiClient_Request(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify auth header
		auth := r.Header.Get("Authorization")
		if auth != "Bearer sdk_testkey" {
			t.Errorf("expected Bearer sdk_testkey, got %s", auth)
		}

		if r.URL.Path == "/api/credentials" && r.Method == "GET" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]map[string]string{{"id": "wf-1"}})
			return
		}

		if r.URL.Path == "/api/guardrails/check" && r.Method == "POST" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]string{"executionId": "ex-1"})
			return
		}

		if r.URL.Path == "/api/forbidden" {
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"error":"Access denied"}`))
			return
		}

		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	client := newApiClient("sdk_testkey", server.URL)

	t.Run("successful GET request", func(t *testing.T) {
		body, err := client.Request("GET", "/api/credentials?teamId=t1", nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(body) == 0 {
			t.Fatal("expected non-empty response")
		}
	})

	t.Run("successful POST request", func(t *testing.T) {
		body, err := client.Request("POST", "/api/guardrails/check", map[string]any{"input": "test"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var result map[string]string
		json.Unmarshal(body, &result)
		if result["executionId"] != "ex-1" {
			t.Errorf("expected executionId=ex-1, got %s", result["executionId"])
		}
	})

	t.Run("error response returns ApiError", func(t *testing.T) {
		_, err := client.Request("GET", "/api/forbidden", nil)
		if err == nil {
			t.Fatal("expected error")
		}
		apiErr, ok := err.(*ApiError)
		if !ok {
			t.Fatalf("expected *ApiError, got %T", err)
		}
		if apiErr.StatusCode != 403 {
			t.Errorf("expected status 403, got %d", apiErr.StatusCode)
		}
	})

	t.Run("404 returns ApiError", func(t *testing.T) {
		_, err := client.Request("GET", "/api/unknown", nil)
		if err == nil {
			t.Fatal("expected error")
		}
		apiErr, ok := err.(*ApiError)
		if !ok {
			t.Fatalf("expected *ApiError, got %T", err)
		}
		if apiErr.StatusCode != 404 {
			t.Errorf("expected status 404, got %d", apiErr.StatusCode)
		}
	})
}

func TestApiClient_RequestJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"id": "wf-1", "name": "test"})
	}))
	defer server.Close()

	client := newApiClient("sdk_test", server.URL)

	var result map[string]string
	err := client.RequestJSON("GET", "/api/executions/wf-1", nil, &result)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result["id"] != "wf-1" {
		t.Errorf("expected id=wf-1, got %s", result["id"])
	}
}

func TestApiClient_ConvenienceMethods(t *testing.T) {
	var got string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = strings.TrimSpace(r.Method + " " + r.URL.RequestURI() + " " + string(body))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("[]"))
	}))
	defer server.Close()

	client := newApiClient("sdk_test", server.URL)

	cases := []struct {
		name, want string
		call       func() ([]byte, error)
	}{
		{"ListExecutions", "GET /api/executions/team/team%2F1?page=0&size=20", func() ([]byte, error) { return client.ListExecutions("team/1", 0, 20) }},
		{"GetExecution", "GET /api/executions/e%201", func() ([]byte, error) { return client.GetExecution("e 1") }},
		{"ListCredentials", "GET /api/credentials?teamId=t", func() ([]byte, error) { return client.ListCredentials("t") }},
		{"GetCosts", "GET /api/sdk/v1/costs?agentId=a", func() ([]byte, error) { return client.GetCosts("agentId=a") }},
		{"GetMetrics", "GET /api/sdk/v1/metrics", func() ([]byte, error) { return client.GetMetrics("") }},
		{"GetGuardrailConfig", "GET /api/sdk/v1/agents/my%20agent/guardrails", func() ([]byte, error) { return client.GetGuardrailConfig("my agent") }},
		{"ListPasses", "GET /api/gateway/team/t/passes", func() ([]byte, error) { return client.ListPasses("t") }},
		{"StopPass", `POST /api/gateway/team/t/passes/p/stop {"reason":"leaked"}`, func() ([]byte, error) { return client.StopPass("t", "p", "leaked") }},
		{"StopPass without a reason", "POST /api/gateway/team/t/passes/p/stop {}", func() ([]byte, error) { return client.StopPass("t", "p", "") }},
		{"ListRequests", "GET /api/gateway/team/t/requests?outcome=BLOCKED", func() ([]byte, error) { return client.ListRequests("t", "outcome=BLOCKED") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.call(); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestClient_Api(t *testing.T) {
	client := New("sdk_test")
	defer client.Close()

	api := client.Api()
	if api == nil {
		t.Fatal("expected non-nil ApiClient")
	}

	// Should be cached
	api2 := client.Api()
	if api != api2 {
		t.Error("expected cached ApiClient instance")
	}
}
