package nodeloom

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ApiClient provides authenticated access to the NodeLoom REST API.
//
// SDK tokens can read, run guardrail checks and stop things.
// They cannot change anything else, so an agent that is taken over cannot lift
// its own limits. Use the NodeLoom app for changes.
type ApiClient struct {
	httpClient *http.Client
	endpoint   string
	apiKey     string
	registry   *ControlRegistry
}

// newApiClient creates a new API client with the given configuration.
func newApiClient(apiKey, endpoint string) *ApiClient {
	return newApiClientWithRegistry(apiKey, endpoint, nil)
}

func newApiClientWithRegistry(apiKey, endpoint string, registry *ControlRegistry) *ApiClient {
	return &ApiClient{
		httpClient: &http.Client{Timeout: 30 * time.Second},
		endpoint:   strings.TrimRight(endpoint, "/"),
		apiKey:     apiKey,
		registry:   registry,
	}
}

// ApiError represents a non-2xx API response.
type ApiError struct {
	StatusCode int
	Body       string
}

func (e *ApiError) Error() string {
	return fmt.Sprintf("API error %d: %s", e.StatusCode, e.Body)
}

// Request makes an authenticated HTTP request to the NodeLoom API.
// The path should include query parameters if needed (e.g., "/api/credentials?teamId=...").
// Pass nil for body on GET/DELETE requests.
func (a *ApiClient) Request(method, path string, body any) ([]byte, error) {
	reqURL := a.endpoint + path

	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal request body: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequest(method, reqURL, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.apiKey)

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("send request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20)) // 10 MB limit
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &ApiError{StatusCode: resp.StatusCode, Body: string(respBody)}
	}

	return respBody, nil
}

// RequestJSON makes an authenticated request and unmarshals the response into dest.
func (a *ApiClient) RequestJSON(method, path string, body any, dest any) error {
	respBody, err := a.Request(method, path, body)
	if err != nil {
		return err
	}
	if dest != nil && len(respBody) > 0 {
		return json.Unmarshal(respBody, dest)
	}
	return nil
}

// ── Convenience Methods ─────────────────────────────────────

// ListExecutions lists the agent runs of a team. The runs are in "content".
func (a *ApiClient) ListExecutions(teamID string, page, size int) ([]byte, error) {
	return a.Request("GET", fmt.Sprintf("/api/executions/team/%s?page=%d&size=%d",
		url.PathEscape(teamID), page, size), nil)
}

// GetExecution gets one agent run with its steps.
func (a *ApiClient) GetExecution(executionID string) ([]byte, error) {
	return a.Request("GET", "/api/executions/"+url.PathEscape(executionID), nil)
}

// ListCredentials lists the stored keys of a team. The keys themselves are never returned.
func (a *ApiClient) ListCredentials(teamID string) ([]byte, error) {
	return a.Request("GET", "/api/credentials?teamId="+url.QueryEscape(teamID), nil)
}

// CheckGuardrails runs guardrail checks on text content.
//
// When the request body includes agentName and the response carries a
// guardrailSessionId, the client caches the id in the control registry so
// subsequent traces attach it for HARD-mode required-guardrail enforcement.
//
// teamID is optional when the SDK token is configured — the backend infers
// the team from the token. Pass an empty string to rely on token-based auth.
func (a *ApiClient) CheckGuardrails(teamID string, body map[string]any) ([]byte, error) {
	path := "/api/guardrails/check"
	if teamID != "" {
		path += "?teamId=" + url.QueryEscape(teamID)
	}
	respBody, err := a.Request("POST", path, body)
	if err != nil {
		return respBody, err
	}
	if a.registry != nil && len(respBody) > 0 {
		var parsed struct {
			GuardrailSessionID string `json:"guardrailSessionId"`
		}
		if jerr := json.Unmarshal(respBody, &parsed); jerr == nil && parsed.GuardrailSessionID != "" {
			agentName, _ := body["agentName"].(string)
			if agentName != "" {
				snap := a.registry.Snapshot(agentName)
				ttl := snap.GuardrailSessionTTLSeconds
				if ttl <= 0 {
					ttl = 300
				}
				a.registry.RecordGuardrailSession(agentName, parsed.GuardrailSessionID, ttl)
			}
		}
	}
	return respBody, nil
}

// GetAgentControl fetches the current remote-control payload for an agent.
// When the client was built with a control registry, the payload is also
// merged into the registry so subsequent traces immediately observe halt state.
func (a *ApiClient) GetAgentControl(agentName string) (*AgentControlPayload, error) {
	body, err := a.Request("GET", "/api/sdk/v1/agents/"+url.PathEscape(agentName)+"/control", nil)
	if err != nil {
		return nil, err
	}
	var payload AgentControlPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode control payload: %w", err)
	}
	if a.registry != nil {
		a.registry.Update(&payload)
	}
	return &payload, nil
}

// ── Costs ───────────────────────────────────────────────────

// GetCosts returns the cost summary. Query parameters: agentId, from and to, as
// ISO 8601 times with a time zone, for example 2026-01-01T00:00:00Z.
func (a *ApiClient) GetCosts(params string) ([]byte, error) {
	path := "/api/sdk/v1/costs"
	if params != "" {
		path += "?" + params
	}
	return a.Request("GET", path, nil)
}

// ── Guardrails and metrics ──────────────────────────────────

// GetGuardrailConfig gets the current guardrail config for an SDK agent (read-only, change it in the NodeLoom app).
func (a *ApiClient) GetGuardrailConfig(agentName string) ([]byte, error) {
	return a.Request("GET", "/api/sdk/v1/agents/"+url.PathEscape(agentName)+"/guardrails", nil)
}

// GetMetrics gets custom metrics aggregation.
func (a *ApiClient) GetMetrics(params string) ([]byte, error) {
	path := "/api/sdk/v1/metrics"
	if params != "" {
		path += "?" + params
	}
	return a.Request("GET", path, nil)
}

// ── Key firewall ────────────────────────────────────────────

// ListPasses lists the passes of a team with their limits and what they spent.
func (a *ApiClient) ListPasses(teamID string) ([]byte, error) {
	return a.Request("GET", "/api/gateway/team/"+url.PathEscape(teamID)+"/passes", nil)
}

// StopPass stops a pass at once. Answers that are still running are cut off.
// Only a team admin can start it again, in the NodeLoom app. The reason is
// shown to your team and may be empty.
func (a *ApiClient) StopPass(teamID, passID, reason string) ([]byte, error) {
	body := map[string]string{}
	if reason != "" {
		body["reason"] = reason
	}
	return a.Request("POST", "/api/gateway/team/"+url.PathEscape(teamID)+
		"/passes/"+url.PathEscape(passID)+"/stop", body)
}

// ListRequests lists calls made with passes, newest first, in "items". Query
// parameters: passId, outcome (ALLOWED, BLOCKED, WAITING, FAILED or CUT_OFF),
// page and size.
func (a *ApiClient) ListRequests(teamID, params string) ([]byte, error) {
	path := "/api/gateway/team/" + url.PathEscape(teamID) + "/requests"
	if params != "" {
		path += "?" + params
	}
	return a.Request("GET", path, nil)
}
