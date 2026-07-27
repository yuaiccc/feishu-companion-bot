# Feishu Companion Bot

一个本地优先、可自行部署的飞书 AI Agent。

它通过飞书长连接实时接收群聊和私聊消息，让模型按需调用记忆、文档、GitHub、搜索和本机工具；在 macOS 上，还会用原生 SwiftUI 灵动岛展示 Agent 当前处于理解、检索、调用工具还是生成阶段。

![macOS 菜单栏灵动岛](docs/assets/macos-agent-island.png)

> 截图中的灵动岛只显示发送者别名、会话类型和处理阶段，不包含消息正文、OpenID 或密钥。

## 它解决什么问题

常见的飞书机器人只是把消息转发给大模型。这个项目更接近一个长期运行的个人 Agent：

- **实时在线**：使用飞书 WebSocket 长连接，不依赖公网 webhook。
- **按需思考**：普通聊天跳过不必要的工具分类；复杂请求再进入 Planner。
- **本地优先**：文档解析、OCR、embedding、媒体存储和部分记忆能力可留在本机。
- **长期记忆**：短期会话、结构化事实、聊天归档、图片归档和关系图谱分层管理。
- **真实工具**：支持 GitHub、PDF、健康检查、外部搜索、媒体检索和消息撤回。
- **过程可见**：飞书流式卡片与 macOS 灵动岛同时反馈 Agent 状态。
- **安全降级**：数据库、CardKit、OCR 或外部 Agent 不可用时，回退到更简单的本地路径。

项目只提供通用底座。人物设定、成员关系、称呼、记忆边界和可选能力均由配置决定；仓库不包含真实聊天记录、媒体文件、访问令牌或私有 profile。

## 核心能力

| 模块 | 能力 |
| --- | --- |
| 飞书交互 | 群聊、私聊、@ 识别、CardKit 流式回复、消息编辑、表情和撤回 |
| Agent 调度 | Function Calling、上下文 Planner、意图快速路径、分阶段延迟日志 |
| 记忆系统 | 短期状态、长期事实、聊天/图片归档、OceanBase 混合检索、GraphRAG |
| 文档 RAG | 本地 MinerU 解析 PDF、语义切片、Ollama embedding、答案引用 |
| 图片理解 | Apple Vision OCR、飞书 OCR 降级、本地视觉模型、内容寻址媒体库 |
| GitHub Agent | 近实时活动轮询、项目摘要、Open Code Review commit 短评 |
| 外部工具 | DeerFlow、OpenClaw、健康检查、本机状态和飞书云文档评论 |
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

- OceanBase SeekDB / MySQL 兼容数据库
- Ollama 与 embedding / vision 模型
- MinerU
- Alibaba Open Code Review
- DeerFlow 或 OpenClaw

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

飞书应用配置见 [docs/飞书配置.md](docs/飞书配置.md)，本地常驻与 GitHub Actions 兜底见 [docs/开源部署.md](docs/开源部署.md)。

## macOS 灵动岛

本地运行时，机器人会编译并缓存一个原生 SwiftUI helper。它使用 accessory application + non-activating panel，不抢焦点、不显示 Dock 图标，也不接触消息正文。

当前界面行为：

- 只占用菜单栏高度，不遮挡应用内容。
- 在硬件刘海两侧展示标题、阶段和简短状态。
- 使用 SwiftUI `interpolatingSpring` 进行带惯性的展开和收回。
- 私聊、群聊被 @、工具调用、记忆检索、模型生成和 OCR 短评期间自动出现。
- 完成或失败后自动收起，空闲时不常驻。

临时关闭：

```env
FEISHU_AGENT_ISLAND=false
```

Linux 和 GitHub Actions 会自动使用无界面实现，不影响机器人回复。

## Open Code Review GitHub 短评

安装 [Alibaba Open Code Review](https://github.com/alibaba/open-code-review) 后，GitHub `PushEvent` 会优先交给本机 `ocr` 审查。机器人从结构化评审中选择最高风险意见，生成一条适合飞书阅读的短评。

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

未安装 OCR、本地找不到仓库、超时或评审失败时，机器人会回退到普通 LLM 短评，再失败则使用仓库元数据摘要。

## 记忆与 RAG

### 轻量模式

不配置数据库时，长期记忆保存在：

```text
memory_data/<PROFILE_ID>/memories.json
```

### OceanBase / SeekDB

```env
MEMORY_ENABLED=true
MEMORY_DATABASE_DSN=user:password@tcp(127.0.0.1:2881)/companion_memory?charset=utf8mb4&parseTime=True&loc=Local

OLLAMA_BASE_URL=http://localhost:11434
OLLAMA_MODEL=qwen3-embedding:0.6b
MEMORY_EMBEDDING_DIMENSION=1024
```

数据库模式支持：

- Bot 自身长期事实记忆
- 全文检索与向量检索加权 RRF
- 只读聊天归档和图片归档
- 关系实体、别名解析和 GraphRAG
- 记忆质量审计、去重和冲突整理

常用命令：

```bash
go run ./cmd/memtool -diagnose
go run ./cmd/memtool -list
go run ./cmd/memtool -search "查询内容"
go run ./cmd/memtool -quality-audit
```

### 本地 PDF

```bash
uv venv .venv-mineru --python python3.12
uv pip install --python .venv-mineru/bin/python 'mineru[pipeline]' six
```

```env
DOCUMENT_RAG_ENABLED=true
MINERU_COMMAND=.venv-mineru/bin/mineru
MINERU_BACKEND=pipeline
MINERU_MODEL_SOURCE=modelscope
```

owner 给机器人发送 PDF 后，文件会在本地完成解析、切片和 embedding。回答会附带 `[文件名#chunk-N]` 引用。

烟测：

```bash
go run ./cmd/docsmoke \
  -pdf /absolute/path/to/test.pdf \
  -query "文档的主要结论是什么"
```

## 图片与媒体

macOS 默认先使用 Apple Vision 的 `VNRecognizeTextRequest`，失败后按配置回退到飞书 OCR。新图片以 SHA-256 内容哈希保存在私有媒体库中，并按 profile 和可见性过滤。

```bash
make build
bin/macos-vision-ocr /absolute/path/to/image.png zh-Hans,en-US
```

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
cmd/bot/             机器人主进程与 GitHub Actions 模式
cmd/doctor/          本地依赖、数据库和飞书健康检查
cmd/docsmoke/        PDF 解析、切片、embedding 与检索烟测
cmd/mediactl/        媒体导入、修复与幂等重新入库
cmd/memtool/         记忆迁移、清洗、检索与诊断
cmd/rageval/         检索质量、隐私边界与延迟评测
cmd/smoke/           飞书真实消息和图片链路测试
internal/feishu/     飞书 OpenAPI、长连接与 CardKit
internal/github/     GitHub 活动、仓库上下文与 Open Code Review
internal/island/     macOS SwiftUI 灵动岛与 Go 事件桥
internal/llm/        OpenAI / Anthropic 协议客户端与工具调用
internal/memory/     分层记忆、OceanBase、混合检索与 GraphRAG
internal/documents/  MinerU 文档解析与本地向量索引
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
