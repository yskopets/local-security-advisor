# Problem

* `auto approve` mode in `Claude Code` is crucial for Agent's autonomous work
* yet, recently it's become subject to heavy ratelimiting

# Solution

* Catch `security advisor` requests rejected by the Anthropic's model due to rate-limiting
  and forward them to a fallback model

# Long-term plan

* for the purposes of this hackathon, `security advisor` requests get forwarded to a OpenAI's `gpt` model
* later, I will extend the solution for forward `security advisor` requests into a leght-weight open-weights model running locally 
  * which will allow to pre-train a simpler model for the security classification task

# Solution

* local LLM proxy to capture `security advisor` requests rejected due to ratelimiting
* LiteLLM running locally that forwards Anthropic-flavored LLM requests to OpenAI'c gpt

# Workflow

```mermaid
sequenceDiagram
    participant CC as Claude Code
    participant LP as Local Proxy
    participant AA as Anthropic Claude API
    participant LLM as LiteLLM
    participant OAI as OpenAI API

    CC->>LP: 1. Send Request (Anthropic format)
    LP->>AA: 2. Forward Request (Anthropic API)
    AA-->>LP: 3. Return HTTP 429 (Rate Limited)
    
    note over LP: (Auto-Approve / Fallback Triggered)
    
    LP->>LLM: 4. Route Request (Anthropic to OpenAI format)
    LLM->>OAI: 5. Forward Request (OpenAI API)
    OAI-->>LLM: 6. Return HTTP 200 and Verdict
    LLM-->>LP: 7. Return Response (Translated to Anthropic format)
    LP-->>CC: 8. Send Final Verdict (Anthropic format)
```

# Demo

1. Run a mock endpoint to simulate Anthropic's 429 (rate-limiting) responses:

```shell
cd helpers/429-simulator/

LISTEN_ADDR=:8181 go run main.go
```

Test it with:

```shell
curl -i -XPOST http://localhost:8181/v1/messages -d '{}'
```

You should get:

```shell
HTTP/1.1 429 Too Many Requests
Content-Security-Policy: default-src 'none'; frame-ancestors 'none'
Content-Type: application/json
Request-Id: req_011CcoZkhXNJEVLSZsgj4JLo
Traceresponse: 00-3ae26868078fdca042439fa6675b9c7e-c7bad52643e2ceaf-01
X-Should-Retry: true
Date: Thu, 09 Jul 2026 00:39:39 GMT
Content-Length: 144

{
  "type": "error",
  "error": {
    "type": "rate_limit_error",
    "message": "Error"
  },
  "request_id": "req_011CcoZkhXNJEVLSZsgj4JLo"
}
```

2. Run LiteLLM to forward Anthropic-flavored LLM requests to OpenAI

```shell
cd helpers/litellm

python3 -m venv .venv
source .venv/bin/activate
pip install -r requirements.txt

export OPENAI_MODEL='openai/gpt-5.3-codex'
export OPENAI_API_KEY='...'

litellm --config config.yaml
```

Test it with:

```shell
# pass local-only key into LiteLLM
export ANTHROPIC_API_KEY=sk-1234567890

curl 'http://127.0.0.1:4000/v1/messages?beta=true' \
  -H "x-api-key: $ANTHROPIC_API_KEY" \
  -H "anthropic-version: 2023-06-01" \
  -H "content-type: application/json" -H "Anthropic-Beta: claude-code-20250219,oauth-2025-04-20,context-1m-2025-08-07,interleaved-thinking-2025-05-14,redact-thinking-2026-02-12,thinking-token-count-2026-05-13,context-management-2025-06-27,prompt-caching-scope-2026-01-05,mid-conversation-system-2026-04-07,extended-cache-ttl-2025-04-11" \
  -d @examples/security-advices/01/anthropic_request_body.json
```

3. Local Security Advisor Proxy (this project)

```shell
cd solution/security-advisor-proxy

export LLM_FALLBACK_ENDPOINT=http://127.0.0.1:4000

# pass local-only key into LiteLLM
export LLM_FALLBACK_API_KEY=sk-1234567890

# send requests into the mock endpoint that is guaranteed to respond with HTTP Status 429
export LLM_ENDPOINT=http://127.0.0.1:8181

go run main.go
```

Test it with:

```shell
# pass local-only key into LiteLLM
export ANTHROPIC_API_KEY=sk-1234567890

curl 'http://127.0.0.1:4000/v1/messages?beta=true' \
  -H "x-api-key: $ANTHROPIC_API_KEY" \
  -H "anthropic-version: 2023-06-01" \
  -H "content-type: application/json" -H "Anthropic-Beta: claude-code-20250219,oauth-2025-04-20,context-1m-2025-08-07,interleaved-thinking-2025-05-14,redact-thinking-2026-02-12,thinking-token-count-2026-05-13,context-management-2025-06-27,prompt-caching-scope-2026-01-05,mid-conversation-system-2026-04-07,extended-cache-ttl-2025-04-11" \
  -d @examples/security-advices/01/anthropic_request_body.json
```
