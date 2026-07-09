#!/usr/bin/env bash
set -euo pipefail

usage() {
  printf 'Usage: %s /path/to/request-folder [curl args...]\n' "$(basename "$0")" >&2
  printf '\nReplays a captured request folder containing anthropic_request_headers.json and optional anthropic_request_body.json.\n' >&2
}

if [[ $# -lt 1 ]]; then
  usage
  exit 2
fi

if ! command -v jq >/dev/null 2>&1; then
  printf 'error: jq is required\n' >&2
  exit 127
fi

if ! command -v curl >/dev/null 2>&1; then
  printf 'error: curl is required\n' >&2
  exit 127
fi

if [[ -z "${ANTHROPIC_API_KEY:-}" ]]; then
  printf 'error: ANTHROPIC_API_KEY is required to set x-api-key\n' >&2
  exit 1
fi

request_dir=${1%/}
shift

headers_file="$request_dir/anthropic_request_headers.json"
body_file="$request_dir/anthropic_request_body.json"

if [[ ! -d "$request_dir" ]]; then
  printf 'error: request folder does not exist: %s\n' "$request_dir" >&2
  exit 1
fi

if [[ ! -f "$headers_file" ]]; then
  printf 'error: missing request headers: %s\n' "$headers_file" >&2
  exit 1
fi

OPENAPI_MAX_TOKENS=${OPENAPI_MAX_TOKENS:-4096}

has_body=false
if [[ -f "$body_file" ]]; then
  has_body=true

  if [[ -z "${OPENAPI_MAX_TOKENS:-}" ]]; then
    printf 'error: OPENAPI_MAX_TOKENS is required to override anthropic_request_body.json max_tokens\n' >&2
    exit 1
  fi

  if [[ ! "$OPENAPI_MAX_TOKENS" =~ ^[1-9][0-9]*$ ]]; then
    printf 'error: OPENAPI_MAX_TOKENS must be a positive integer\n' >&2
    exit 1
  fi

  tmp_body_file=$(mktemp "${TMPDIR:-/tmp}/replay-request-body.XXXXXX")
  cleanup() {
    rm -f "$tmp_body_file"
  }
  trap cleanup EXIT

  jq --argjson max_tokens "$OPENAPI_MAX_TOKENS" '.max_tokens = $max_tokens' "$body_file" > "$tmp_body_file"
  body_file="$tmp_body_file"
fi

curl --silent --show-error "$@" --config <(
  jq -r --arg body "$body_file" --argjson has_body "$has_body" '
    def required($name): .[$name] // error("missing " + $name);
    def skip_header:
      (.key | startswith(":"))
      or (.key == "Content-Length")
      or (.key == "Accept-Encoding")
      or (.key == "Host")
      or ((.key | ascii_downcase) == "authorization")
      or ((.key | ascii_downcase) == "x-tars-api-key")
      or ((.key | ascii_downcase) == "x-api-key");

    "request = " + (required(":method") | @json),
    "url = " + (("http" + "://" + "127.0.0.1:4000" + required(":path")) | @json),
    (to_entries[]
      | select((skip_header) | not)
      | "header = " + ((.key + ": " + .value) | @json)),
    "header = " + (("x-api-key: " + env.ANTHROPIC_API_KEY) | @json),
    (if $has_body then
      "data-binary = " + (("@" + $body) | @json)
    else
      empty
    end)
  ' "$headers_file"
)
