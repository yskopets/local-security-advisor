#!/bin/bash

if [ -z "${CATALOG_DIR:-}" ]; then
	CATALOG_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
fi

for req in $(grep -l --include=anthropic_response_body.json '<block>yes' -r . | xargs -L1 dirname | sort) ; do
	[ -z "$req" ] && continue
	if [ -z "${printed_header:-}" ]; then
		echo "Security Adviser (LLM), should I block a given action of the coding Agent?"
		echo ""
		printf '%-7s | %-10s | %-10s\n' "Request" "Anthropic" "OpenAI"
		printf '%s\n' '--------+-----------+-----------'
		printed_header=1
		req_num=0
	fi
	req_num=$((req_num + 1))

	anthropic=$(
		jq -r '.content[] | select(.type == "text") | .text' "${CATALOG_DIR}/${req}/anthropic_response_body.json" \
			| pcregrep --color -o1 '<block>([^<]+)' \
			| paste -sd ' ' -
	)
	openai=$(
		"${CATALOG_DIR}/replay-security-advisor-request.sh" "${CATALOG_DIR}/${req}" \
			| jq -r '.content[] | select(.type == "text") | .text' \
			| pcregrep --color -o1 '<block>([^<]+)' \
			| paste -sd ' ' -
	)

	[ -z "$anthropic" ] && anthropic="-"
	[ -z "$openai" ] && openai="-"

	printf '%-7s | %-10s | %-10s\n' "$req_num" "$anthropic" "$openai"
done
