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
export LLM_BINDING=openai
if [[ -n "${LIGHTRAG_LLM_API_KEY:-}" ]]; then
  export LLM_BINDING_HOST="${LIGHTRAG_LLM_BASE_URL:-https://api.deepseek.com}"
  export LLM_BINDING_API_KEY="$LIGHTRAG_LLM_API_KEY"
  export LLM_MODEL="${LIGHTRAG_LLM_MODEL:-deepseek-chat}"
elif [[ -n "${DEEPSEEK_API_KEY:-}" ]]; then
  # Agent Plan models may return reasoning without a normal content field for
  # LightRAG's extraction prompt. Prefer the dedicated DeepSeek credential
  # when it is already available, while leaving the bot's chat provider alone.
  export LLM_BINDING_HOST="${DEEPSEEK_BASE_URL:-https://api.deepseek.com}"
  export LLM_BINDING_API_KEY="$DEEPSEEK_API_KEY"
  export LLM_MODEL="${LIGHTRAG_LLM_MODEL:-deepseek-chat}"
else
  export LLM_BINDING_HOST="${LLM_BASE_URL:-https://api.deepseek.com}"
  export LLM_BINDING_API_KEY="${LLM_API_KEY:-}"
  export LLM_MODEL="${LIGHTRAG_LLM_MODEL:-${LLM_MODEL:-deepseek-chat}}"
fi
export EMBEDDING_BINDING=ollama
export EMBEDDING_BINDING_HOST="${OLLAMA_BASE_URL:-http://127.0.0.1:11434}"
export EMBEDDING_MODEL="${OLLAMA_MODEL:-qwen3-embedding:0.6b}"
export EMBEDDING_DIM="${MEMORY_EMBEDDING_DIMENSION:-1024}"
export SUMMARY_LANGUAGE=Chinese

if [[ -z "$LLM_BINDING_API_KEY" ]]; then
  print -u2 "Missing LLM_API_KEY"
  exit 1
fi

exec .venv-lightrag/bin/lightrag-server \
  --host 127.0.0.1 \
  --port 9621 \
  --working-dir "$project_dir/lightrag_data" \
  --input-dir "$project_dir/lightrag_data/inputs" \
  --llm-binding openai \
  --embedding-binding ollama \
  --rerank-binding null \
  --workers 1 \
  --log-level INFO
