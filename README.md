# Feishu Companion Bot

一个本地优先、可自行部署的飞书 AI Agent。

它通过飞书长连接实时接收群聊和私聊消息，让模型按需调用记忆、文档、GitHub、搜索和本机工具；在 macOS 上，还会用原生 SwiftUI 灵动岛展示 Agent 当前处于理解、检索、调用工具还是生成阶段。

![macOS 菜单栏灵动岛](docs/assets/macos-agent-island.png)

> 截图中的灵动岛只显示发送者别名、会话类型和处理阶段，不包含消息正文、OpenID 或密钥。

## 它解决什么问题

常见的飞书机器人只是把消息转发给大模型。这个项目更接近一个长期运行的个人 Agent：

- **实时在线**：使用飞书 WebSocket 长连接，不依赖公网 webhook。
- **按需思考**：普通聊天跳过不必要的工具分类；复杂请求再进入 Planner。
- **本地优先**：文档解析、OCR、媒体存储和部分记忆能力可留在本机；embedding 可选本地或 Agent Plan。
- **长期记忆**：短期会话、结构化事实、聊天归档、图片归档和关系图谱分层管理。
- **真实工具**：支持 GitHub、PDF、健康检查、外部搜索、媒体检索和消息撤回。
- **本机 Harness**：可让聊天、意图分类、Planner、记忆整理、搜索总结和 GitHub 项目解释统一调用本机 Claude Code CLI。
- **过程可见**：飞书流式卡片与 macOS 灵动岛同时反馈 Agent 状态。
- **安全降级**：LightRAG、CardKit、OCR 或外部 Agent 不可用时，回退到更简单的本地路径。

项目只提供通用底座。人物设定、成员关系、称呼、记忆边界和可选能力均由配置决定；仓库不包含真实聊天记录、媒体文件、访问令牌或私有 profile。

## 核心能力

| 模块 | 能力 |
| --- | --- |
| 飞书交互 | 群聊、私聊、@ 识别、CardKit 流式回复、消息编辑、表情和撤回 |
| Agent 调度 | Function Calling、上下文 Planner、意图快速路径、分阶段延迟日志 |
| 记忆系统 | 短期状态、本地 JSON 长期事实、Agent Plan / Ollama 语义检索 |
| 文档 RAG | MinerU 解析 PDF、LightRAG 图谱/向量索引、REST 检索与答案引用 |
| 图片理解 | 飞书 OCR、本地 Apple Vision OCR 回退、内容寻址媒体库 |
| GitHub 近况翻译 | 先记住项目在帮助谁，再把每次工作进展翻译成普通人能懂的话 |
| 外部工具 | DeerFlow、本机 Claude Code 搜索、健康检查、本机状态和飞书云文档评论 |
| macOS 界面 | 菜单栏高度内的 SwiftUI 灵动岛、弹簧动画、自动收起 |

## 运行流程

```text
飞书事件
  ├─ 幂等、时效和成员身份检查
  ├─ 普通聊天快速路径 / 工具意图分类
  ├─ 上下文 Planner
  ├─ 按需检索记忆、图片、文档或外部信息
  ├─ 上下文预算与隐私脱敏
  ├─ 当前模型生成
  └─ CardKit 流式回复 + macOS 灵动岛状态
```

用户可见的回复完成后，表情、情绪分析和长期记忆整理会转入后台，不再阻塞飞书事件 ACK。

## 快速开始

### 1. 环境要求

- Go 1.26.2（以 `go.mod` 为准）
- 一个已发布的飞书企业自建应用
- OpenAI Chat Completions、Anthropic Messages，或兼容其中一种协议的模型服务
- macOS 灵动岛需要 Xcode Command Line Tools

以下依赖均为可选：

- Ollama 与本地 embedding / vision 模型
- MinerU
- LightRAG
- Alibaba Open Code Review
- DeerFlow
- Claude Code CLI（可选；需配置网页搜索/浏览 MCP）

### 2. 获取与构建

```bash
git clone https://github.com/yuaiccc/feishu-companion-bot.git
cd feishu-companion-bot

cp .env.example .env
make test
make build
```

### 3. 最低配置

```env
FEISHU_APP_ID=cli_xxx
FEISHU_APP_SECRET=xxx
FEISHU_BOT_OPEN_ID=ou_xxx
FEISHU_CHAT_ID=oc_xxx
FEISHU_OWNER_OPEN_ID=ou_xxx

LLM_PROVIDER=volcengine-agent-plan
LLM_PROTOCOL=auto
LLM_API_KEY=ark_xxx
LLM_BASE_URL=https://ark.cn-beijing.volces.com/api/plan/v3
LLM_MODEL=glm-5.2

PROFILE_ID=default
DRY_RUN=true
```

`LLM_PROVIDER` 内置以下预设：

- `volcengine-agent-plan`
- `anthropic`
- `openai`
- `deepseek`

显式设置的 `LLM_PROTOCOL`、`LLM_BASE_URL` 和 `LLM_MODEL` 始终优先。Base URL 可以是服务前缀，也可以是完整的 `/v1/messages` 或 `/chat/completions` 地址。

### 4. 自检与启动

```bash
go run ./cmd/doctor
go run ./cmd/doctor -online
./bin/bot
```

默认 `DRY_RUN=true`，机器人只打印结果而不发送。完成飞书权限和事件订阅配置、通过 smoke test 后，再改为 `false`。

飞书应用配置见 [docs/飞书配置.md](docs/飞书配置.md)，本地常驻部署见 [docs/开源部署.md](docs/开源部署.md)。

## macOS 灵动岛

本地运行时，机器人会编译并缓存一个原生 SwiftUI helper。它使用 accessory application + non-activating panel，不抢焦点、不显示 Dock 图标，也不接触消息正文。

当前界面行为：

- 只占用菜单栏高度，不遮挡应用内容。
- 在硬件刘海两侧展示标题、阶段和简短状态。
- 使用 SwiftUI `interpolatingSpring` 进行带惯性的展开和收回。
- 私聊、群聊被 @、工具调用、记忆检索、模型生成和 GitHub 近况整理期间自动出现。
- 本地进程收到群消息后若超过 90 秒仍未完成回复，会持续显示“待回复”；成功回复后自动清除。
- 完成或失败后自动收起，空闲时不常驻。

临时关闭：

```env
FEISHU_AGENT_ISLAND=false
```

Linux 会自动使用无界面实现，不影响机器人回复。

## GitHub 近况的白话解释

机器人第一次遇到一个项目时，会先读一遍项目介绍，把“这个项目在帮助谁、解决什么事情”保存成一条背景事实。以后每次出现新的工作进展，都会结合这条背景，用一两句日常语言解释“这次在忙什么、会让谁更方便”。

项目背景保存在 `memory_data/<PROFILE_ID>/state.json` 的 `project_abstracts` 中。同一项目会直接复用，不会随着每次动态反复改写。

安装 [Alibaba Open Code Review](https://github.com/alibaba/open-code-review) 后，GitHub `PushEvent` 仍会交给本机 `ocr` 检查，但检查结果只作为后台证据。飞书里不会出现风险等级、接口、重构、可维护性等面向开发者的说法。

```bash
npm install -g @alibaba-group/open-code-review
ocr llm test
```

```env
GITHUB_PROJECT_AGENT_ENABLED=true

GITHUB_OPEN_CODE_REVIEW_ENABLED=true
GITHUB_OPEN_CODE_REVIEW_COMMAND=
GITHUB_OPEN_CODE_REVIEW_TIMEOUT_SECONDS=120
GITHUB_OPEN_CODE_REVIEW_MAX_FILES=12
GITHUB_LOCAL_REPO_ROOTS=
```

为了控制时间与额度，评审遵守以下边界：

- 只处理包含 commit SHA 的代码推送。
- GitHub remote 必须与本地 checkout 一致。
- commit 必须真实存在于本地仓库。
- 默认最多审查 12 个变更文件。
- OCR 任务串行运行，并有独立超时。
- 删分支、Star、Fork 等非代码事件不会触发 OCR。

未安装 OCR、本地找不到仓库、超时或检查失败时，机器人仍会根据已保存的项目背景生成白话解释；证据不足时会明确使用保守说法，不猜测具体效果。

## Redis：队列、缓存与可靠执行

Redis 是可选的本地基础设施。启用后，日报使用 Redis Streams 保存待执行任务；GitHub 动态、私有仓库提交和仓库上下文使用短期缓存；日报发送使用幂等标记和分布式锁，避免机器人重启、多实例运行或重复触发造成重复推送。

```env
REDIS_QUEUE_ENABLED=true
REDIS_FEATURES_ENABLED=true
REDIS_URL=redis://127.0.0.1:6379/0
REDIS_STREAM=github_digest_jobs
REDIS_GROUP=github-digest-workers
REDIS_CONSUMER=mac-local
REDIS_MESSAGE_STREAM=feishu_message_jobs
REDIS_MESSAGE_GROUP=feishu-message-workers
REDIS_MESSAGE_CONSUMER=mac-local-messages

# 可按部署规模调整
REDIS_CACHE_TTL_SECONDS=300
REDIS_IDEMPOTENCY_TTL_SECONDS=2592000
REDIS_LOCK_TTL_SECONDS=1800
```

RedisInsight 连接同一个实例后，在 Browse 中搜索 `*` 可以查看：

```text
github_digest_jobs              日报 Stream 队列
feishu_message_jobs             飞书入站消息 Stream 队列
feishu_message_jobs:dead        超过重试次数的死信消息
github:cache:events:*           GitHub 动态缓存
github:cache:commits:*          私有仓库提交缓存
github:cache:repo:*             仓库信息缓存
github:digest:sent:*            已发送事件的幂等记录
github:digest:lock:*            正在执行的日报锁
```

缓存默认 5 分钟后过期，仓库信息默认保留 12 小时；幂等记录默认保留 30 天；日报执行结束后分布式锁会主动释放。正常情况下 Stream 的 `Pending` 应为 0，失败任务最多自动重试 5 次，仍失败会转入对应的 `:dead` Stream 供排查。

RedisInsight 只是管理界面，不需要一直打开；Redis 服务本身需要运行。Redis 不可用时，GitHub 缓存会回退到接口直连，日报队列会回退到进程内调度，已有的本地状态仍会用于基础去重。

## 记忆与 RAG

### 本地记忆

机器人在线运行时，长期记忆固定保存在：

```text
memory_data/<PROFILE_ID>/memories.json
```

`MEMORY_DATABASE_DSN` 只保留给旧数据迁移和离线评测工具；主机器人不再依赖 OceanBase/MySQL。文档图谱由 LightRAG 管理，个人事实记忆与文档知识库彼此隔离。

常用命令：

```bash
go run ./cmd/memtool -diagnose
go run ./cmd/memtool -list
go run ./cmd/memtool -search "查询内容"
go run ./cmd/memtool -quality-audit
```

### PDF：MinerU → LightRAG

```bash
uv venv .venv-mineru --python python3.12
uv pip install --python .venv-mineru/bin/python 'mineru[pipeline]' six

uv venv .venv-lightrag --python python3.12
uv pip install --python .venv-lightrag/bin/python 'lightrag-hku[api]'
umask 077
openssl rand -hex 32 > .lightrag-api-key
```

```env
DOCUMENT_RAG_ENABLED=true
DOCUMENT_RAG_BACKEND=lightrag
MINERU_COMMAND=.venv-mineru/bin/mineru
MINERU_BACKEND=pipeline
MINERU_MODEL_SOURCE=modelscope
LIGHTRAG_BASE_URL=http://127.0.0.1:9621
LIGHTRAG_API_KEY_FILE=.lightrag-api-key
LIGHTRAG_LLM_MODEL=doubao-seed-2-0-mini-260215
LIGHTRAG_QUERY_MODE=mix
LIGHTRAG_FALLBACK_LOCAL=true
MEMORY_EMBEDDING_PROVIDER=ark
MEMORY_EMBEDDING_BASE_URL=https://ark.cn-beijing.volces.com/api/plan/v3
MEMORY_EMBEDDING_MODEL=doubao-embedding-vision-251215
MEMORY_EMBEDDING_DIMENSION=1024
```

启动 REST 服务：

```bash
./scripts/run_lightrag.sh
```

owner 给机器人发送 PDF 后，MinerU 先生成结构化 Markdown，LightRAG 再异步抽取实体关系并建立图谱/向量索引。`scripts/run_lightrag.sh` 会让建图、mix 查询和向量化都走 Agent Plan 专属 `/api/plan/v3`；本地兼容层只监听 `127.0.0.1`，用于把 LightRAG 的标准 embedding 请求转换为火山多模态 embedding 请求。查询优先走 LightRAG REST API；服务不可用或无结果时回退到本地索引。回答会附带来源引用。

烟测：

```bash
go run ./cmd/docsmoke \
  -pdf /absolute/path/to/test.pdf \
  -query "文档的主要结论是什么"
```

## 图片与媒体

默认先使用飞书 OCR，触发限流或接口失败时回退到 macOS Apple Vision 的 `VNRecognizeTextRequest`。本版本暂不启用本地 Ollama 视觉兜底；新图片以 SHA-256 内容哈希保存在私有媒体库中，并按 profile 和可见性过滤。

```bash
make build
bin/macos-vision-ocr /absolute/path/to/image.png zh-Hans,en-US
```

## 外部搜索

搜索可以直接调用本机 Claude Code CLI。将 `.env` 设置为：

```env
EXTERNAL_SEARCH_ENABLED=true
EXTERNAL_SEARCH_BACKEND=claude_code
CLAUDE_CODE_CLI=/Users/你的用户名/.local/bin/claude
```

Claude Code 必须在当前用户环境中拥有可用的网页搜索或浏览 MCP；没有联网工具时，机器人会按安全策略返回“搜索未接通”，不会把模型记忆中的链接当成搜索结果。调用使用无会话持久化模式，不会把每次搜索写成新的 Claude Code 会话。

搜索进程使用 `--permission-mode dontAsk`，并在每次调用中禁用 `Bash`、`Edit`、`Write`、`NotebookEdit`、`Agent`、`Skill` 以及本地读文件工具，同时关闭 Chrome 控制。权限是这次搜索进程级别的，不会修改你平时使用 Claude Code 的全局权限；未显式允许的工具会直接拒绝，不会等待群聊里人工确认。

如果希望整个机器人后端的模型调用都走本机 Claude Code，再设置：

```env
LLM_BACKEND=claude_code
CLAUDE_CODE_CLI=/Users/你的用户名/.local/bin/claude
```

这只替换“模型推理 harness”，不会把飞书、Redis、GitHub、OCR、向量 embedding 等业务基础设施交给 Claude Code；工具执行仍由 Go 后端控制。

导入已有媒体：

```bash
# 默认只预览
go run ./cmd/mediactl -sources "/path/to/export,/path/to/photos"

# 确认后写入
go run ./cmd/mediactl -sources "/path/to/export,/path/to/photos" -apply
```

## 验证与诊断

```bash
# 单元测试与构建
make test
make build

# 飞书真实链路
go run ./cmd/smoke -mode stream
go run ./cmd/smoke -mode image -image /absolute/path/to/test.png

# 检索评测
cp cmd/rageval/eval/sample.jsonl memory_data/default/retrieval-eval.jsonl
go run ./cmd/rageval -input memory_data/default/retrieval-eval.jsonl
```

聊天主链路会记录分阶段延迟：

```text
[延迟] chat_reply: total=... intent=... planning=... read_messages=... memory=... generation=... delivery=...
```

这些数字是各阶段的独立耗时，而不是累计时间。

## 隐私与安全

仓库默认忽略：

- `.env` 与密钥
- 本地日志和运行状态
- 聊天、媒体和文档数据
- 私有人物 profile
- 编译二进制与本地 Agent 目录

公开或部署前建议检查：

```bash
git status --short
git diff --check
git grep -nE 'sk-|cli_[A-Za-z0-9]+|ou_[A-Za-z0-9]+|password@tcp'
```

不要提交真实聊天归档、照片、评测报告、数据库口令、飞书应用密钥或个人 OpenID。完整边界见 [.github/SECURITY.md](.github/SECURITY.md)。

## 项目结构

```text
cmd/bot/             本地机器人主进程
cmd/doctor/          本地依赖、模型和飞书健康检查
cmd/docsmoke/        PDF 解析、切片、embedding 与检索烟测
cmd/embeddingproxy/  Agent Plan 多模态 embedding 的本机 OpenAI 兼容层
cmd/mediactl/        媒体导入、修复与幂等重新入库
cmd/memtool/         记忆迁移、清洗、检索与诊断
cmd/rageval/         检索质量、隐私边界与延迟评测
cmd/smoke/           飞书真实消息和图片链路测试
internal/feishu/     飞书 OpenAPI、长连接与 CardKit
internal/github/     GitHub 活动、仓库上下文与 Open Code Review
internal/island/     macOS SwiftUI 灵动岛与 Go 事件桥
internal/llm/        OpenAI / Anthropic 协议客户端与工具调用
internal/memory/     本地 JSON 长期记忆与 Agent Plan / Ollama 语义检索
internal/documents/  MinerU 解析、LightRAG REST 与本地向量降级
internal/media/      内容寻址媒体库
internal/ocr/        Apple Vision OCR 调用层
internal/safety/     Prompt injection 与公开文本安全处理
profiles/            人物设定与成员映射示例
web/                 本地记忆审计与关系图谱面板
```

## 相关文档

- [飞书应用配置](docs/飞书配置.md)
- [本地常驻与开源部署](docs/开源部署.md)
- [HKUDS 项目接入评估](docs/HKUDS项目接入评估.md)
- [贡献指南](.github/CONTRIBUTING.md)
- [安全策略](.github/SECURITY.md)

## License

[MIT](LICENSE)
