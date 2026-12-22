# NodeLoom Go SDK

[NodeLoom](https://nodeloom.io) is a firewall for AI agents. It limits what they may spend and do, keeps your provider keys out of their reach, and asks a person before something important happens.

You do not need this SDK to use a pass: any OpenAI or Claude client works (see [Use a pass](#use-a-pass)). The SDK adds four things:

- **Ask a person**: one line before a payment or a delete, and your app goes on or stops
- **Agent activity**: see each agent run, its model calls, tool calls and token usage in NodeLoom
- **Guardrail checks**: check text for prompt injection, personal data and your own rules
- **Remote stop**: an agent you stop in NodeLoom can no longer start new runs

## Features

- Fire-and-forget telemetry that never blocks or crashes your application
- Zero external dependencies (only Go standard library)
- Automatic batching and retry with exponential backoff
- Thread-safe client with functional options pattern
- Channel-based bounded queue prevents unbounded memory growth
- Graceful shutdown with configurable timeout

## Requirements

- Go 1.25+

## Installation

```bash
go get github.com/nodeloom/nodeloom-sdk-go
```

## Quick Start

```go
package main

import (
    "github.com/nodeloom/nodeloom-sdk-go"
)

func main() {
    client := nodeloom.New("sdk_your_api_key")
    defer client.Close()

    trace := client.Trace("my-agent", nodeloom.WithInput(map[string]any{
        "query": "What is NodeLoom?",
    }))

    span := trace.Span("openai-call", nodeloom.SpanTypeLLM,
        nodeloom.WithSpanInput(map[string]any{
            "messages": []map[string]any{
                {"role": "user", "content": "What is NodeLoom?"},
            },
        }),
    )
    span.SetOutput(map[string]any{"text": "NodeLoom is a firewall for AI agents."})
    span.SetTokenUsage(15, 20, "gpt-5.6-terra")
    span.End()

    trace.End(nodeloom.StatusSuccess, nodeloom.WithOutput(map[string]any{
        "response": "NodeLoom is a firewall for AI agents.",
    }))
}
```

## Use a pass

Create a pass in NodeLoom, then change the key and the address in the client you already use. Nothing else changes, and the real key never reaches your app.

```go
import (
    "github.com/anthropics/anthropic-sdk-go"
    anthropicoption "github.com/anthropics/anthropic-sdk-go/option"
    "github.com/openai/openai-go/v3"
    "github.com/openai/openai-go/v3/option"
)

openaiClient := openai.NewClient(
    option.WithBaseURL("https://api.nodeloom.io/gw/openai/v1/"),
    option.WithAPIKey("nlp_your_pass"),
)
claudeClient := anthropic.NewClient(
    anthropicoption.WithBaseURL("https://api.nodeloom.io/gw/anthropic/"),
    anthropicoption.WithAPIKey("nlp_your_pass"),
)
```

| Provider | Address |
|----------|---------|
| OpenAI | `https://api.nodeloom.io/gw/openai/v1` |
| Claude | `https://api.nodeloom.io/gw/anthropic` |

If you host NodeLoom yourself, use your own address instead of `https://api.nodeloom.io`. A pass (`nlp_...`) is for model and tool calls. The SDK itself uses an API token (`sdk_...`).

## Ask a person

Give your app a pass and set two variables: `NODELOOM_PASS`, and `NODELOOM_ENDPOINT` if you host NodeLoom yourself.

```go
// Reads NODELOOM_PASS and NODELOOM_ENDPOINT
answer, err := nodeloom.Ask(ctx, "send_payment", map[string]any{"amount": 4200, "recipient": "ACME"})
if err != nil {
    return err
}
if answer.Approved() {
    sendPayment(4200, "ACME")
}
```

The rules and policies of your team answer at once, or a person decides in NodeLoom or Slack, and sees every detail you send. The call waits until then. Without a decision the request expires after 24 hours.

Only `approved` means yes. The status can also be `refused` or `expired`, and problems such as a stopped pass raise an error. Rules for an action start with `app/`, like `app/send_payment`.

Each call is a question of its own. If your app may restart while it waits, set `nodeloom.WithAskKey("invoice-1093")`: asking again with the same key and details returns to the first question. A deadline on the context limits how long you wait, and asking again with the same key picks the question up later.

`NewPassClient(token, endpoint)` takes the pass and the address from your code instead.

## Traces and Spans

A **trace** represents a single end-to-end agent execution. A **span** represents a unit of work within a trace.

### Span Types

| Type | Description |
|------|-------------|
| `SpanTypeLLM` | Language model call |
| `SpanTypeTool` | Tool or function invocation |
| `SpanTypeRetrieval` | Vector search or data retrieval |
| `SpanTypeChain` | Pipeline or chain of steps |
| `SpanTypeAgent` | Sub-agent invocation |
| `SpanTypeCustom` | User-defined operation |

### Nested Spans

```go
parentSpan := trace.Span("agent-step", nodeloom.SpanTypeAgent)
childSpan := trace.ChildSpan("llm-call", nodeloom.SpanTypeLLM, parentSpan,
    nodeloom.WithSpanInput(map[string]any{"prompt": "Hello"}),
)
childSpan.SetOutput(map[string]any{"response": "Hi there!"})
childSpan.SetTokenUsage(10, 20, "gpt-5.6-terra")
childSpan.End()
parentSpan.End()
```

### Custom Metrics

```go
client.Metric("answer_seconds", 1.8, "s", map[string]string{"region": "eu"})
```

### Error Handling

```go
span.EndWithError(errors.New("connection timeout"))

trace.End(nodeloom.StatusError, nodeloom.WithError("agent execution failed"))
```

### Span State Methods

```go
span.SetInput(map[string]any{"prompt": "Hello"})
span.SetOutput(map[string]any{"response": "Hi"})
span.SetStatus("error")
span.SetTokenUsage(150, 200, "gpt-5.6-terra")
span.SetMetadata(map[string]any{"model_version": "latest"})
```

All span methods are thread-safe.

## Guardrail Checks

```go
// The team is taken from your API token, so the first argument can be empty.
body, err := client.Api().CheckGuardrails("", map[string]any{
    "text":                  userInput,
    "detectPromptInjection": true,
    "redactPii":             true,
    "agentName":             "my-agent",
})
```

The answer is JSON. Do not send the text to the model when `passed` is `false`.

The check runs on the text you send. It does not look at anything you do not pass to it.

## Remote Stop

When someone stops an agent, or the whole team, in NodeLoom, the SDK learns about it with the next batch of activity or within 60 seconds, and `TraceWithControl` returns `ErrAgentHalted` when the agent starts a new trace:

```go
trace, err := client.TraceWithControl("my-agent")
if errors.Is(err, nodeloom.ErrAgentHalted) {
    return err // the agent was stopped
}
defer trace.End(nodeloom.StatusSuccess)
```

`Trace` does not return an error. Check `trace.IsHalted()` when you use it. If you forget, the SDK logs a warning the first time it hands out a stopped trace for an agent.

The stop is cooperative and cached. Your code has to check it, and the SDK only knows the last answer it got from NodeLoom. If NodeLoom can't be reached, the SDK treats the agent as not stopped, so your agent keeps running. Passes are different: they are checked on the server for every call, so a stopped pass is refused even when the SDK is out of date.

A program that has just started does not know about an earlier stop until its first batch. Call `client.Api().GetAgentControl("my-agent")` first if that matters.

This stops agents that use the SDK to start their runs. To cut off model access no matter what the agent does, stop its pass. New calls are refused at once, and answers that are still running are cut off within seconds. The API token needs the Operator role for this:

```go
_, err := client.Api().StopPass(teamID, passID, "Key may have leaked")
```

## API Access

`client.Api()` reads data from NodeLoom: agent runs, passes, calls, costs, metrics and stored keys (names only, never the key). An API token can read, run guardrail checks, report activity, and stop agents and passes. It cannot change anything else, so an agent that is taken over cannot lift its own limits. Make changes in the NodeLoom app.

## Configuration

```go
client := nodeloom.New("sdk_your_api_key",
    nodeloom.WithEndpoint("https://api.nodeloom.io"),
    nodeloom.WithEnvironment("production"),
    nodeloom.WithAgentVersion("1.0.0"),
    nodeloom.WithBatchSize(100),
    nodeloom.WithFlushInterval(5 * time.Second),
    nodeloom.WithMaxQueueSize(10000),
)
defer client.Close()
```

| Option | Default | Description |
|--------|---------|-------------|
| `WithEndpoint` | `https://api.nodeloom.io` | NodeLoom API base URL |
| `WithEnvironment` | `production` | Deployment environment label |
| `WithAgentVersion` | `""` | Version string for the agent |
| `WithBatchSize` | `100` | Max events per batch |
| `WithFlushInterval` | `5s` | Duration between automatic flushes |
| `WithControlPollInterval` | `60s` | Time between checks for a remote stop, 0 to turn them off |
| `WithMaxQueueSize` | `10,000` | Max queued events before dropping |

## Running Tests

```bash
go test ./...
```

## Releasing

Raise `SDKVersion` in `config.go` and write the notes in `release-notes/<version>.md` in the same change: plain sentences, each change on a line starting with `- `, no commit titles. CI checks them with `scripts/check-release-notes.sh`, and the release uses them as the GitHub release notes.

## License

MIT
