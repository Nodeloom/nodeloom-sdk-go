package nodeloom

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const askID = "0b9f0c5e-0000-4000-8000-000000000001"

type askReply struct {
	status int
	body   string
}

type askedCall struct {
	method, uri, auth string
	body              struct {
		Action  string         `json:"action"`
		Details map[string]any `json:"details"`
		Key     string         `json:"key"`
	}
}

func said(status string) askReply {
	return askReply{200, `{"id":"` + askID + `","status":"` + status + `","message":"m","comment":null}`}
}

// askServer gives the replies in order and keeps what was asked.
func askServer(t *testing.T, replies ...askReply) (*PassClient, *[]askedCall) {
	t.Helper()
	calls := &[]askedCall{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := askedCall{method: r.Method, uri: r.RequestURI, auth: r.Header.Get("Authorization")}
		_ = json.NewDecoder(r.Body).Decode(&call.body)
		*calls = append(*calls, call)
		reply := askReply{500, "no more replies"}
		if len(*calls) <= len(replies) {
			reply = replies[len(*calls)-1]
		}
		if reply.status == 302 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(reply.status)
		_, _ = w.Write([]byte(reply.body))
	}))
	t.Cleanup(server.Close)
	t.Setenv("NODELOOM_PASS", "nlp_test")
	t.Setenv("NODELOOM_ENDPOINT", server.URL+"/")
	client, err := NewPassClient("", "")
	if err != nil {
		t.Fatal(err)
	}
	client.pause = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	return client, calls
}

func TestAskWaitsForThePersonAndSaysYes(t *testing.T) {
	client, calls := askServer(t, said("waiting"), said("waiting"), said("approved"))
	answer, err := client.Ask(context.Background(), "send_payment", map[string]any{"amount": 4200})
	if err != nil || !answer.Approved() || answer.Comment != "" {
		t.Fatalf("got %+v, %v", answer, err)
	}
	first, second := (*calls)[0], (*calls)[1]
	if first.method != "POST" || first.uri != "/gw/ask" || first.auth != "Bearer nlp_test" ||
		first.body.Action != "send_payment" || first.body.Details["amount"] != 4200.0 || first.body.Key == "" {
		t.Errorf("unexpected question %+v", first)
	}
	if second.method != "GET" || second.uri != "/gw/ask/"+askID+"?wait=45" {
		t.Errorf("unexpected second call %+v", second)
	}
}

func TestAskTakesNothingElseForAYes(t *testing.T) {
	for _, status := range []string{"refused", "expired"} {
		client, _ := askServer(t, said(status))
		answer, err := client.Ask(context.Background(), "send_payment", nil)
		if err != nil || answer.Approved() || string(answer.Status) != status {
			t.Errorf("%s: got %+v, %v", status, answer, err)
		}
	}
	if (*Answer)(nil).Approved() {
		t.Error("no answer is not a yes")
	}
}

func TestAskUsesOneKeyPerQuestion(t *testing.T) {
	client, calls := askServer(t, askReply{503, ""}, askReply{429, ""}, said("approved"), said("approved"), said("approved"))
	for i, opts := range [][]AskOption{nil, nil, {WithAskKey("order-7")}} {
		if _, err := client.Ask(context.Background(), "send_payment", nil, opts...); err != nil {
			t.Fatal(i, err)
		}
	}
	key := func(i int) string { return (*calls)[i].body.Key }
	if key(0) != key(1) || key(1) != key(2) || key(2) == key(3) || key(4) != "order-7" {
		t.Errorf("unexpected keys %+v", *calls)
	}
}

func TestAskFailsWithoutAClearAnswer(t *testing.T) {
	for _, reply := range []askReply{{403, `{"error":{"message":"This pass was stopped."}}`}, {200, `{"status":"sure"}`},
		{200, "<html>"}, {200, `{"status":"waiting"}`}, {302, ""}} {
		client, calls := askServer(t, reply)
		answer, err := client.Ask(context.Background(), "send_payment", nil)
		var problem *ApiError
		if answer != nil || !errors.As(err, &problem) || len(*calls) != 1 {
			t.Errorf("%+v: got %+v, %v after %d calls", reply, answer, err, len(*calls))
		}
		if reply.status == 403 && !strings.Contains(err.Error(), "stopped") {
			t.Errorf("the reason is missing in %v", err)
		}
	}
}

func TestAskStopsWithTheContext(t *testing.T) {
	client, _ := askServer(t, said("waiting"))
	ctx, cancel := context.WithCancel(context.Background())
	client.pause = func(context.Context, time.Duration) error { cancel(); return ctx.Err() }
	if answer, err := client.Ask(ctx, "send_payment", nil); answer != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("got %+v, %v", answer, err)
	}
}

func TestAskNeedsAPass(t *testing.T) {
	t.Setenv("NODELOOM_PASS", "")
	if _, err := Ask(context.Background(), "send_payment", nil); err == nil || !strings.Contains(err.Error(), "NODELOOM_PASS") {
		t.Errorf("got %v", err)
	}
}
