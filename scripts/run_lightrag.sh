#!/bin/zsh
set -euo pipefail

project_dir=${0:A:h:h}
cd "$project_dir"

if [[ ! -x .venv-lightrag/bin/lightrag-server ]]; then
  print -u2 "LightRAG is not installed. Run: uv venv --python 3.12 .venv-lightrag && uv pip install --python .venv-lightrag/bin/python 'lightrag-hku[api]'"
  exit 1
fi
if [[ ! -f .env ]]; then
  print -u2 "Missing .env"
  exit 1
fi
if [[ ! -s .lightrag-api-key ]]; then
  print -u2 "Missing .lightrag-api-key"
  exit 1
fi

set -a
source .env
set +a

export LIGHTRAG_API_KEY="$(<.lightrag-api-key)"
agent_plan_key="${LLM_API_KEY:-${ARK_AGENT_PLAN_API_KEY:-}}"
agent_plan_base_url="${LLM_BASE_URL:-https://ark.cn-beijing.volces.com/api/plan/v3}"

if [[ -z "$agent_plan_key" ]]; then
  print -u2 "Missing LLM_API_KEY or ARK_AGENT_PLAN_API_KEY"
  exit 1
fi
if [[ "$agent_plan_base_url" != *"/api/plan/v3"* ]]; then
  print -u2 "Refusing non-Agent-Plan LLM_BASE_URL: $agent_plan_base_url"
  exit 1
fi

export LLM_BINDING=openai
export LLM_BINDING_HOST="$agent_plan_base_url"
export LLM_BINDING_API_KEY="$agent_plan_key"
export LLM_MODEL="${LIGHTRAG_LLM_MODEL:-doubao-seed-2-0-mini-260215}"

export ARK_EMBEDDING_BASE_URL="${MEMORY_EMBEDDING_BASE_URL:-$agent_plan_base_url}"
export ARK_EMBEDDING_API_KEY="${MEMORY_EMBEDDING_API_KEY:-$agent_plan_key}"
export ARK_EMBEDDING_MODEL="${MEMORY_EMBEDDING_MODEL:-doubao-embedding-vision-251215}"
export ARK_EMBEDDING_DIMENSION="${MEMORY_EMBEDDING_DIMENSION:-1024}"
export EMBEDDING_PROXY_API_KEY="$LIGHTRAG_API_KEY"
export EMBEDDING_BINDING=openai
export EMBEDDING_BINDING_HOST="http://127.0.0.1:9622/v1"
export EMBEDDING_BINDING_API_KEY="$EMBEDDING_PROXY_API_KEY"
export EMBEDDING_MODEL="$ARK_EMBEDDING_MODEL"
export EMBEDDING_DIM="${MEMORY_EMBEDDING_DIMENSION:-1024}"
export EMBEDDING_USE_BASE64=false
export SUMMARY_LANGUAGE=Chinese

mkdir -p .cache
go_binary="${GO_BINARY:-/usr/local/go/bin/go}"
if [[ ! -x "$go_binary" ]]; then
  go_binary="$(command -v go 2>/dev/null || true)"
fi
if [[ -z "$go_binary" || ! -x "$go_binary" ]]; then
  print -u2 "Go toolchain not found; set GO_BINARY to an absolute path"
  exit 1
fi
"$go_binary" build -o .cache/ark-embedding-proxy ./cmd/embeddingproxy
.cache/ark-embedding-proxy &
embedding_proxy_pid=$!

cleanup() {
  kill "$embedding_proxy_pid" "${lightrag_pid:-}" 2>/dev/null || true
}
trap cleanup EXIT INT TERM

.venv-lightrag/bin/lightrag-server \
  --host 127.0.0.1 \
  --port 9621 \
  --working-dir "$project_dir/lightrag_data" \
  --input-dir "$project_dir/lightrag_data/inputs" \
  --llm-binding openai \
  --embedding-binding openai \
  --rerank-binding null \
  --workers 1 \
  --log-level INFO &
lightrag_pid=$!
wait "$lightrag_pid"
