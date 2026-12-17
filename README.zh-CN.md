# dgate

[English](README.md) | **简体中文**

面向多 Agent 的**「本地确定性硬锁 + 后台静默防忘助手」** CLI（纯 Go + 单一零传递依赖的 TOML 解析器，可交叉编译为 macOS / Linux / Windows 静态单二进制，`CGO_ENABLED=0`）。

挂在 Claude Code、Antigravity (`agy`)、Codex CLI、Omnigent 或 Git `pre-push` 上，在 **0ms** 本地执行确定性硬规范与 `@invariant` 防篡改硬锁，并在后台由「门禁 ↔ 主 AI」静默完成文档/妥协自查闭环——无需在每个仓库维护 `AGENTS.md`，也绝不向用户弹出技术审稿选项。

## 两层静默架构

### Layer 1：本地确定性硬引擎（0ms、0 API、精确 `file:line`）
每次检查优先运行，命中即以精确 `file:line` 和源码片段后台硬拦（exit `2`），且**不会被 `--max-retries` 自动放行**：

- **`non_english_code_or_comments`**：检查源码新增行中的非英文注释或标识符（自动跳过 Markdown/文档、常见 i18n 目录与代码中的本地化 UI 字符串；可在 `config.toml` 用 `[rules.non_english_code_or_comments] enabled = false` 关闭）。
- **`inline_unit_tests`**：拦截生产源码中新增的内联单测块（如 Rust `#[cfg(test)]` / `mod tests`、Go 非 `*_test.go` 中的 `func Test...(*testing.T)`、Python/JS 内联单测，自动排除独立测试目录与测试文件；可在 `config.toml` 关闭）。
- **`@invariant` 非标准实现防篡改硬锁**：保护受现实环境约束的非标准实现。一旦 diff 删除/修改了 `@invariant` 注释行，或改动了其紧邻受保护代码块，立即后台硬拦，禁止 AI 以“最佳实践/代码整洁”为由擅自重构；仅当确认用户明确要求解除约束时，才可配合 `dgate --dismiss <diff_hash> --reason "..."` 放行。
- **隐私隔离（`local_only_paths`）**：在 `~/.config/dgate/config.toml` 配置目录前缀、`~`、`/**` 或 glob；命中仓库强制只跑 Layer 1，绝不向任何外部 API 发送 diff。

### Layer 2：后台轻量语义层（`gemini-decision-2`）
仅在未命中 `local_only_paths` **且** 存在待查语义规则时调用（无文档且无自定义规则的仓库 0ms 直接跳过云端 API）：

- **精简规则集**（默认在 `with_docs` 模式生效）：`doc_or_spec_contradiction`、`doc_drift_needs_update`、`undocumented_workaround_or_deviation`（核对新引入的非标准妥协是否补齐 `@invariant` 贴身注释与仓库文档），以及用户自定义的 `[rules.<name>]`。
- **静默 `VERIFY` 闭环（零人类打扰）**：彻底取消面向人类的灰色区弹窗。语义层命中（`>= threshold`，默认 `0.75`）时输出克制的后台 `[dgate] VERIFY` 提醒，明确告知门禁看不到对话历史与用户原始意图——真漏则由主 AI 静默补齐；确系误报或用户明确要求，严禁盲目改代码，静默执行 `dgate --dismiss <diff_hash> --reason "<简洁理由>"` 放行。
- **0 输出 token + 免费额度友好**：基于 Google AI Studio Decisions API（默认 `37,500` 输入 token 预算、0 output tokens），配合 `.git/.dgate_cache.json` 去重、Layer 2 `--max-retries` 防循环、按语言栈自动 Lint 提醒与无业务侵入的全局审计日志（`dgate log`）。

### 仓库级与文件夹级规则
- **全局零侵入 `[[scopes]]`**（`~/.config/dgate/config.toml`）：无需往业务仓库放任何文件，按仓库路径（支持 `~`、目录前缀、`/**`、glob 与软链目录）定制 `local_only`、`lint_reminder`、`threshold` 与规则开关，多条命中按顺序合并。
- **安全白名单 `<repo>/.dgate/project.toml` + `[[paths]]`**：可选单文件支持仓库级 `[rules.*]`、`lint_reminder` 与文件夹/文件级 `[[paths]]`（`dir/**`、`**/*.ext`、`dir/*`、`*.ext`）。`ignore = true` 跳过 `non_english_code_or_comments` 与 `inline_unit_tests`，默认仍保留 `@invariant` 防篡改保护。严禁覆盖 `api_key`、`endpoint`、`model`、`local_only*`、`log_*`、`userinfo`、`threshold` 等全局安全项；可用 `allow_project_config = false`（或 `DGATE_ALLOW_PROJECT_CONFIG=0`）全局关闭。

### 无业务侵入全局审计日志（`dgate log`）
- 默认以单行 JSONL 追加写入 `$XDG_STATE_HOME/dgate/events.jsonl`（未设置时为 `~/.local/state/dgate/events.jsonl`；目录 `0700`、文件 `0600`，超 5MB 自动轮转为 `.1`，绝不落盘源码 snippet 或 `api_key`，I/O 异常静默降级）。
- 随时用 `dgate log` 抽查历史与 AI 自辩放行理由（支持 `--limit`、`--dismissed`、`--repo <path|.>`、`--status`、`--json`）。

完整设计与背景见 [`docs/DESIGN.md`](docs/DESIGN.md)、[`docs/PAIN_POINTS.md`](docs/PAIN_POINTS.md) 与 [`docs/SCOPE_REDUCTION.md`](docs/SCOPE_REDUCTION.md)。

## 安装与编译

```bash
export GEMINI_API_KEY="your-google-ai-studio-key"

# 安装到 $GOBIN / $GOPATH/bin（全局可用 dgate）
go install ./cmd/dgate
# 或使用 Makefile 安装 / 编译当前平台二进制
make install
make build

# 交叉编译全平台单二进制（输出到 dist/，支持 macOS/Linux/Windows）
make cross
```

## 常用命令

```bash
# 检查当前仓库工作区改动（默认）
dgate

# 预览本地检查结果、嗅探模式、生效规则与估算 token（不调 API）
dgate --dry-run

# 检查指定提交范围（适合 pre-push / PR）
dgate --range main..HEAD

# 静默放行经自核确认的误报或用户明确要求（写入缓存，下次 0ms 放行）
dgate --dismiss current --reason "user explicitly requested this behavior"

# 查看全局审计日志（或专门抽查 AI 自辩放行记录）
dgate log --limit 20
dgate log --dismissed --repo .

# 输出 JSON 结果 / 调整阈值
dgate --json --threshold 0.80
```

## 接入全局钩子

`hooks/` 和 `examples/` 目录下已提供开箱即用的配置与示例模板：

- `hooks/claude-settings.json`：合并到 `~/.claude/settings.json`（Claude Code `SessionStart` + `Stop` 钩子）
- `hooks/antigravity-hooks.json`：合并到 `~/.gemini/config/hooks.json`（Antigravity `SessionStart` + `Stop` 钩子，通过原生 `dgate hook agy` 输出严格 protojson 并以 exit `0` 结束）
- `hooks/omnigent-policy.yaml`：接入 Omnigent 全局验证门禁
- `hooks/git-pre-push.sh`：配置为全局 Git `pre-push` 钩子
- `examples/config.example.toml`：复制到 `~/.config/dgate/config.toml`，统一配置 `local_only_paths`、`[[scopes]]`、`log_*`、`allow_project_config`、`api_key`、Layer 1/Layer 2 规则开关、自定义规则以及 `userinfo`（`SessionStart` 通过 `dgate context` 自动注入，**硬性限制不超过 512 个非空白字符**，超限退出 `2` 拦截）
- `examples/project.example.toml`：复制到 `<repo>/.dgate/project.toml`，按需配置白名单内的仓库级与文件夹级（`[[paths]]`）规则

## 配置文件（`~/.config/dgate/config.toml`）

所有全局设置都放在单一可选的 TOML 文件 `~/.config/dgate/config.toml` 中（路径可用 `--config` 或 `DGATE_CONFIG_FILE` 覆盖）：

```toml
# 可选设置（注释中为内置默认值）：
#model = "gemini-decision-2"
#threshold = 0.75
#max_tokens = 37500
#max_retries = 2
#timeout = 15.0
#lint_reminder = true

# API Key（GEMINI_API_KEY 环境变量优先于此值；建议 chmod 600）：
#api_key = ""

# 隐私隔离：命中路径的仓库仅跑 Layer 1 本地检查，绝不外发 diff：
local_only_paths = ["~/work/private", "~/clients/**"]

# 通过 `dgate context` 注入的用户画像（不超过 512 个非空白字符）：
userinfo = "我是 vibe coding 用户，请用平实的语言汇报结论。"

# 按需关闭某条 Layer 1 本地规则：
#[rules.inline_unit_tests]
#enabled = false

# 新增自定义 Layer 2 语义规则：
[rules.prefer_real_e2e_over_mocks]
mode = "all"
instructions = "Does the GIT DIFF replace real end-to-end verification with brittle mocks?"
```

优先级严格为：**CLI 参数 > 环境变量 > config.toml > 内置默认值**。

## 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `GEMINI_API_KEY` | 无 | Google AI Studio API Key（优先于 `config.toml` 中的 `api_key`；未设置时默认 fail-open，加 `--strict-api` 改为失败拦截） |
| `DGATE_MODEL` | `gemini-decision-2` | 模型名 |
| `DGATE_THRESHOLD` | `0.75` | Layer 2 `VERIFY` 阈值 `[0, 1]` |
| `DGATE_MAX_TOKENS` | `37500` | 单次请求的估算输入 token 上限 |
| `DGATE_MAX_RETRIES` | `2` | 同一 diff 连续触发 Layer 2 `VERIFY` 的防循环上限（不绕过 Layer 1） |
| `DGATE_TIMEOUT` | `15.0` | HTTP 超时秒数 |
| `DGATE_LINT_REMINDER` | `1` | 设为 `0` 关闭按语言栈的自动 Lint 提醒 |
| `DGATE_ALLOW_PROJECT_CONFIG` | `1` | 设为 `0` 全局忽略 `<repo>/.dgate/project.toml` |
| `DGATE_LOG_FILE` | `$XDG_STATE_HOME/dgate/events.jsonl` | 全局 JSONL 审计日志路径（默认 `~/.local/state/dgate/events.jsonl`） |
| `DGATE_LOG_ENABLED` | `1` | 设为 `0` 关闭全局审计日志 |
| `DGATE_CONFIG_FILE` | `~/.config/dgate/config.toml` | 统一 TOML 配置文件路径 |
| `DGATE_SKIP` | 空 | 设为 `1` 临时跳过检查 |

## 运行测试

```bash
go test -v ./...
```
