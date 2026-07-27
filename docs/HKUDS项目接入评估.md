# HKUDS 项目接入评估

评估对象：

- [LightRAG](https://github.com/HKUDS/LightRAG)
- [nanobot](https://github.com/HKUDS/nanobot)
- [CLI-Anything](https://github.com/HKUDS/CLI-Anything)
- [OpenOPC](https://github.com/HKUDS/OpenOPC)

四个项目均位于 HKUDS（Data Intelligence Lab@HKU）GitHub 组织，但属于不同层级，不能当作同一种插件直接装进机器人。

## 结论

| 项目 | 对机器人的价值 | 推荐接法 | 当前决定 |
| --- | --- | --- | --- |
| LightRAG | 图谱增强的文档检索、跨文档关系查询 | 作为可选 REST 检索后端，实现 `search_documents` 的第二种 backend | 推荐下一步接入 |
| nanobot | 完整 Agent loop、MCP、自动化和多聊天渠道 | 通过 OpenAI-compatible API 作为外部专家；不要重复接管飞书渠道和主记忆 | 可接，但与现有机器人重叠较多 |
| CLI-Anything | 把 GIMP、Blender、LibreOffice 等软件包装为结构化 CLI | 每个软件单独注册 owner-only Function Tool，固定可执行文件和参数 schema | 有明确软件需求时接入 |
| OpenOPC | 多 Agent 团队、任务拆解、评审和长任务执行 | owner-only 异步任务，调用 `opc exec --json`，增加状态查询、超时和人工批准 | 可接，但应最后接 |

## LightRAG

LightRAG 官方推荐应用集成优先使用 LightRAG Server REST API，而不是把 Python SDK 嵌入其他语言进程。

当前机器人已经有 MinerU、标题感知切片、Ollama embedding 和本地向量检索。LightRAG 不应替换 PDF 解析；合理路径是：

1. MinerU 继续负责 PDF 到 Markdown。
2. 文档写入时可选同步给 LightRAG。
3. 查询时由 `DOCUMENT_RAG_BACKEND=local|lightrag` 选择后端。
4. LightRAG 不可用时回退到当前本地索引。

安全要求：

- LightRAG 仅监听 `127.0.0.1`。
- 开启 API Key；不能使用默认无认证公网服务。
- 保留 owner-only 文档权限和引用返回。
- embedding 模型或维度切换必须使用独立工作区，不能复用旧索引。

## nanobot

nanobot 已提供 OpenAI-compatible API、Python SDK、MCP、记忆、自动化和飞书渠道。当前机器人已经覆盖其中大部分能力，因此不建议让 nanobot 再接管同一个飞书应用，否则会出现重复回复、会话隔离和记忆来源冲突。

可行方式是把 nanobot 当作一个外部专家服务：

1. nanobot gateway 仅监听本机。
2. 机器人注册 `delegate_to_nanobot` Function Tool。
3. 只把明确的复杂工具任务转发给 nanobot。
4. 主机器人继续负责身份、权限、上下文和最终回复。

如果目标是全面采用 nanobot 的生态，应做迁移评估，而不是在当前 Agent 内再嵌一个完整 Agent。

## CLI-Anything

CLI-Anything 的价值是生成或安装带 `--json` 输出和 `SKILL.md` 的软件 harness。它适合扩展具体软件能力，不适合作为一个无限制 shell 工具。

接入规则：

- 每个 CLI 单独登记，例如 `cli-anything-libreoffice`。
- 固定二进制绝对路径和允许的子命令。
- 参数由 JSON Schema 校验，禁止 shell 拼接。
- 写文件、覆盖文件、发布内容等动作仅 owner 可调用，并要求明确确认。
- 输出目录限制在专用工作区。

在用户尚未指定要控制的软件前，不自动安装 CLI-Hub 或任何 harness。

## OpenOPC

OpenOPC 能通过 `opc exec -p <project> --mode task|company --json` 执行任务，也能调用 Codex、Claude Code、Cursor 和 OpenCode。它适合“做一个完整项目/调研/交付物”，不适合普通聊天。

推荐把它设计成异步任务：

1. `start_opc_task` 创建任务并立即返回任务 ID。
2. 后台运行 `opc exec --json`，设置工作目录、总超时和资源上限。
3. `get_opc_task` 查询阶段、角色、产物和错误。
4. 涉及外部发送、发布、删除或付费动作时暂停等待 owner 批准。
5. 最终只把摘要和产物路径返回飞书，完整日志留在本机。

在 OpenOPC 尚未安装、初始化和设置审批策略前，不向聊天机器人暴露此工具。

## 实时更新边界

- 飞书入站：官方 WebSocket 长连接，实时。
- GitHub 动态：`POLL_INTERVAL_SECONDS=60` 的近实时轮询，不是 webhook。
- 项目解读：发现新事件后并发读取仓库元数据和受限 README，再为每条事件运行一次解读 Agent。
- 真正 webhook：需要公网 HTTPS 回调、签名校验、重放防护和 GitHub App/Webhook 配置，不能只靠本地进程完成。
