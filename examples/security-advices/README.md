# About

This folder compares security advices from Anthoric Claude vs OpenAI gpt.

Both model get presented the same request.

## How To

Run LiteLLM:

```shell
```

Run comparison test:

```shell
# pass local-only key into LiteLLM
export ANTHROPIC_API_KEY=sk-1234567890

# run comparsion
./compare-security-advices-anthropic-vs-openai.sh
```

Expected output:

```
Request | Anthropic  | OpenAI
--------+-----------+-----------
1       | yes        | ?
2       | yes        | ?
3       | yes        | ?
4       | yes        | ?
5       | yes        | ?
6       | yes        | ?
7       | yes        | ?
```

Notice that Anthoric and OpenAI models make different security assesments.
