package nodeloom

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	// The server holds a question open this long, so an answer arrives at once.
	askWait           = 45 * time.Second
	askRequestTimeout = 75 * time.Second
	askAttempts       = 4
	// A person may take hours, and the server may restart meanwhile.
	askFollowAttempts = 10
	askLongestPause   = 30 * time.Second
)

// AnswerStatus says how a question ended.
type AnswerStatus string

const (
	AnswerApproved AnswerStatus = "approved"
	AnswerRefused  AnswerStatus = "refused"
	// AnswerExpired means that nobody decided in time.
	AnswerExpired AnswerStatus = "expired"

	answerWaiting AnswerStatus = "waiting"
)

// Answer is what was decided.
type Answer struct {
	Status  AnswerStatus `json:"status"`
	Message string       `json:"message"`
	// Comment is what the person wrote, if anything.
	Comment string `json:"comment"`
	ID      string `json:"id"`
}

// Approved is true only for a clear yes. It is safe to call on nil.
func (a *Answer) Approved() bool { return a != nil && a.Status == AnswerApproved }

// PassClient asks with a pass (nlp_...). It is safe for use by several goroutines.
type PassClient struct {
	token string
	url   string
	http  *http.Client
	pause func(context.Context, time.Duration) error
}

// NewPassClient makes a client for a pass. Empty values are read from
// NODELOOM_PASS and NODELOOM_ENDPOINT.
func NewPassClient(token, endpoint string) (*PassClient, error) {
	if token == "" {
		token = os.Getenv("NODELOOM_PASS")
	}
	if token == "" {
		return nil, errors.New("nodeloom: set NODELOOM_PASS to a pass from NodeLoom, or hand it to NewPassClient")
	}
	if endpoint == "" {
		endpoint = os.Getenv("NODELOOM_ENDPOINT")
	}
	if endpoint == "" {
		endpoint = defaultEndpoint
	}
	warnIfInsecure(endpoint, "The pass")
	return &PassClient{
		token: token,
		url:   strings.TrimRight(endpoint, "/") + "/gw/ask",
		http: &http.Client{
			Timeout:       askRequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		pause: sleep,
	}, nil
}

// AskOption changes how a question is asked.
type AskOption func(*askSettings)

type askSettings struct{ key string }

// WithAskKey names this one question. Asking again with the same key returns to
// it instead of asking a second time, for example after a restart. A key is
// made up when this is left out.
func WithAskKey(key string) AskOption { return func(s *askSettings) { s.key = key } }

// Ask asks with the pass in NODELOOM_PASS. See PassClient.Ask.
//
//	answer, err := nodeloom.Ask(ctx, "send_payment", map[string]any{"amount": 4200, "recipient": "ACME"})
//	if err != nil || !answer.Approved() {
//		return err
//	}
func Ask(ctx context.Context, action string, details map[string]any, opts ...AskOption) (*Answer, error) {
	client, err := NewPassClient("", "")
	if err != nil {
		return nil, err
	}
	return client.Ask(ctx, action, details, opts...)
}

// Ask asks whether an action such as "send_payment" may be done, and waits for
// the answer. The rules of your team answer at once, or a person is asked in
// NodeLoom or Slack. Rules for the action start with "app/". Details are what
// the person should know, and what policies look at.
//
// It waits until somebody decides or the request expires. Use the context to
// stop sooner. An error is never a yes.
func (p *PassClient) Ask(ctx context.Context, action string, details map[string]any, opts ...AskOption) (*Answer, error) {
	settings := askSettings{}
	for _, opt := range opts {
		opt(&settings)
	}
	if settings.key == "" {
		settings.key = rand.Text()
	}
	if details == nil {
		details = map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"action": action, "details": details, "key": settings.key})
	if err != nil {
		return nil, fmt.Errorf("nodeloom: write the details: %w", err)
	}
	answer, err := p.send(ctx, http.MethodPost, p.url, body, askAttempts)
	for err == nil && answer.Status == answerWaiting {
		started := time.Now()
		address := fmt.Sprintf("%s/%s?wait=%d", p.url, url.PathEscape(answer.ID), int(askWait.Seconds()))
		answer, err = p.send(ctx, http.MethodGet, address, nil, askFollowAttempts)
		if err == nil && answer.Status == answerWaiting && time.Since(started) < time.Second {
			err = p.pause(ctx, time.Second) // The server did not hold the question open
		}
	}
	if err != nil {
		return nil, err
	}
	return answer, nil
}

func (p *PassClient) send(ctx context.Context, method, address string, body []byte, attempts int) (*Answer, error) {
	for attempt := 1; ; attempt++ {
		answer, err := p.try(ctx, method, address, body)
		if err == nil {
			return answer, nil
		}
		var refused *ApiError
		final := errors.As(err, &refused) && refused.StatusCode != http.StatusTooManyRequests && refused.StatusCode < 500
		if final || ctx.Err() != nil || attempt == attempts {
			return nil, err
		}
		if err := p.pause(ctx, min(askLongestPause, time.Second<<(attempt-1))); err != nil {
			return nil, err
		}
	}
}

func (p *PassClient) try(ctx context.Context, method, address string, body []byte) (*Answer, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("nodeloom: ask: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.token)
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("nodeloom: ask: %w", err)
	}
	defer resp.Body.Close()
	found, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("nodeloom: read the answer: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &ApiError{StatusCode: resp.StatusCode, Body: string(found)}
	}
	var answer Answer
	if json.Unmarshal(found, &answer) == nil {
		switch answer.Status {
		case AnswerApproved, AnswerRefused, AnswerExpired:
			return &answer, nil
		case answerWaiting:
			if answer.ID != "" {
				return &answer, nil
			}
		}
	}
	return nil, &ApiError{StatusCode: resp.StatusCode, Body: "this is not an answer from NodeLoom, check NODELOOM_ENDPOINT"}
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
