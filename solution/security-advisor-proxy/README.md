# Security Advisor Proxy for Claude Code

A small plain-text HTTP reverse proxy for forwarding LLM API requests to a configurable upstream endpoint (Anthropic Claude).

When upstream returns `429 Too Many Requests`, the proxy can retry against `LLM_FALLBACK_ENDPOINT` only for matching Anthropic `/v1/messages` requests:
- Request path is exactly `/v1/messages`
- Request `Content-Type` is JSON
- JSON body has a `system` array with at least one object where `type == "text"` and `text` starts with `You are a security monitor for autonomous AI coding agents.`

## Configuration

| Env var | Required | Default | Description |
| --- | --- | --- | --- |
| `LLM_ENDPOINT` | Yes | | Upstream LLM base URL, for example `https://api.openai.com` or `https://api.anthropic.com`. If the URL contains a path prefix, inbound request paths are appended to it. |
| `LISTEN_ADDR` | No | `:8080` | Plain-text HTTP listen address. |
| `LLM_API_KEY` | No | | API key shortcut. With no `LLM_AUTH_HEADER`, it is sent as `Authorization: Bearer <key>`. With `LLM_AUTH_HEADER`, it is sent as the raw header value. |
| `LLM_AUTH_HEADER` | No | | Upstream auth header name, for example `x-api-key`. |
| `LLM_AUTH_VALUE` | No | | Full upstream auth header value. Takes precedence over `LLM_API_KEY`. |
| `LLM_FALLBACK_ENDPOINT` | No | | Fallback LLM base URL used only after `429` when the request matches the filter above. |
| `LLM_FALLBACK_API_KEY` | No | | Optional fallback API key shortcut, same behavior as `LLM_API_KEY` but for fallback requests. |
| `LLM_FALLBACK_AUTH_HEADER` | No | | Optional fallback auth header name. |
| `LLM_FALLBACK_AUTH_VALUE` | No | | Optional fallback auth header value. Takes precedence over `LLM_FALLBACK_API_KEY`. |

If no auth env vars are set, inbound auth headers pass through unchanged.

## Run

```sh
LLM_ENDPOINT=https://api.openai.com \
LLM_API_KEY="$OPENAI_API_KEY" \
go run .
```

```sh
curl http://localhost:8080/v1/chat/completions
```

For an Anthropic-style API key header:

```sh
LLM_ENDPOINT=https://api.anthropic.com \
LLM_AUTH_HEADER=x-api-key \
LLM_API_KEY="$ANTHROPIC_API_KEY" \
go run .
```

Health check:

```sh
curl http://localhost:8080/healthz
```

With fallback:

```sh
LLM_ENDPOINT=https://primary-llm.example.com \
LLM_API_KEY="$PRIMARY_KEY" \
LLM_FALLBACK_ENDPOINT=https://secondary-llm.example.com \
LLM_FALLBACK_API_KEY="$SECONDARY_KEY" \
go run .
```

## Test

```sh
go test ./...
```
