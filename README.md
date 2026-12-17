# dgate

基于 Google AI Studio **`gemini-decision-2`** 的零配置代码改动语义门禁 CLI（纯 Go 标准库，零第三方依赖，可交叉编译为 macOS / Linux / Windows 静态单二进制）。

用于挂在 Claude Code、Antigravity (`agy`)、Codex CLI、Omnigent 或 Git `pre-push` 上，在 Agent 结束回合或推送代码前，用一次 ~120ms~800ms、0 输出 token 的 Decisions API 调用拦截高置信度风险，无需在每个仓库维护 `AGENTS.md`，也无需额外配置只读评审成员。

## 核心设计

- **有文档 / 无文档自动切换**：自动嗅探仓库内的 `docs/`、`spec/`、`kb/`、`README.md` 等文档与配套测试/脚本。有文档时额外核对“实现是否违背文档约束”和“文档是否漏更新”；无文档时自动降级，不编造文档问题。
- **内置个人工程偏好 + 全局规则扩展**：
  - 默认内置 `inline_or_low_value_tests` 规则：优先有意义的 E2E 测试，拦截内联在业务源码里的单元测试（如内联 `#[cfg(test)]` 块）和无意义的样板/空壳单测；确有必要的单元测试应放在独立测试文件中。
  - 默认内置 `non_english_code_or_comments` 规则：要求源码文件中的代码标识符、注释和 docstring 均使用英语编写（不影响面向用户的本地化文档或 i18n 文案）。
  - 默认内置 `undocumented_workaround_or_deviation` 规则：当因特殊环境需要刻意偏离常规最佳实践时，要求同时补齐源码内的英文原因注释与仓库文档沉淀；沉淀完整后，后续审计会自动识别为已确认的约束，避免反复误报。
  - 支持在 `~/.config/dgate/rules.json`（或 `--rules` / `DGATE_RULES_FILE`）配置跨仓库生效的个人偏好规则（新增规则或用 `"enabled": false` 关闭某条内置规则），参考 `examples/user-rules.example.json`。
- **三档静默/协商门禁（不吹毛求疵、拿不准问用户）**：
  - `< 0.45`：静默放行（exit `0`）。
  - `0.45 ~ 0.75`（灰色区）：exit `2` 并输出 `[dgate] NEEDS_USER_DECISION`（`--json` 为 `"status": "ask_user"`），指示 Agent 先向用户弹出交互选项（修复 / 执行 `dgate --allow <diff_hash>` 本次放行 / 调整全局规则），且同一 diff 最多只问一次。
  - `>= 0.75`：高置信风险（`BLOCKED`，exit `2`），由 Agent 直接复核修复。
- 完整架构与设计取舍见 [`docs/DESIGN.md`](docs/DESIGN.md)。
- **自动 Lint 提醒**：检测到源码改动时，根据语言栈自动提醒运行对应静态检查工具（如 `cargo clippy`、`golangci-lint`/`go vet`、`ruff check`、`npm run lint`、`clang-tidy`、`shellcheck`），零额外 token 消耗；仅改文档时不打扰，也可通过 `DGATE_LINT_REMINDER=0` 关闭。
- **防死循环 + 缓存去重**：结果缓存在 `.git/.dgate_cache.json`（不污染工作区）。相同 diff 已通过时 0ms 直接放行；相同 diff 连续拦截达到 `--max-retries`（默认 `2` 次）后自动防循环放行；支持 `DGATE_SKIP=1` 临时跳过。
- **免费额度友好**：默认输入预算 `37,500` token（Google AI Studio 免费层 `50,000 TPM` 的 75%），单次请求 0 output tokens。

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

# 仅预览嗅探结果、模式和估算 token（不调 API、不需要 Key）
dgate --dry-run

# 检查指定提交范围（适合 pre-push / PR）
dgate --range main..HEAD

# 输出 JSON 结果 / 调整阈值
dgate --json --threshold 0.80
```

## 接入全局钩子

`hooks/` 和 `examples/` 目录下已提供开箱即用的配置与示例模板：

- `hooks/claude-settings.json`：合并到 `~/.claude/settings.json`（Claude Code `Stop` 钩子）
- `hooks/antigravity-hooks.json`：合并到 `~/.gemini/config/hooks.json`（Antigravity `Stop` 钩子）
- `hooks/omnigent-policy.yaml`：接入 Omnigent 全局验证门禁
- `hooks/git-pre-push.sh`：配置为全局 Git `pre-push` 钩子
- `examples/user-rules.example.json`：复制到 `~/.config/dgate/rules.json` 自定义跨仓库偏好规则
- `examples/userinfo.example.md`：复制到 `~/.config/dgate/userinfo.md` 配置用户画像与沟通风格（`SessionStart` 通过 `dgate context` 自动注入，**硬性限制不超过 512 个非空白字符**，超限直接退出 `2` 拦截）

## 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `GEMINI_API_KEY` | 无 | Google AI Studio API Key（未设置时默认 fail-open 跳过，加 `--strict-api` 可改为失败拦截） |
| `DGATE_MODEL` | `gemini-decision-2` | 模型名 |
| `DGATE_ASK_THRESHOLD` | `0.45` | 灰色区询问用户阈值 `[0, 1]`（设为 `>= DGATE_THRESHOLD` 可关闭） |
| `DGATE_THRESHOLD` | `0.75` | 高置信直接拦截阈值 `[0, 1]` |
| `DGATE_MAX_TOKENS` | `37500` | 单次请求的估算输入 token 上限 |
| `DGATE_MAX_RETRIES` | `2` | 同一 diff 连续拦截上限 |
| `DGATE_RULES_FILE` | `~/.config/dgate/rules.json` | 全局个人偏好规则文件路径 |
| `DGATE_USERINFO_FILE` | `~/.config/dgate/userinfo.md` | 用户画像与沟通风格文件路径（硬上限 512 非空白字符） |
| `DGATE_SKIP` | 空 | 设为 `1` 临时跳过检查 |

## 运行测试

```bash
go test -v ./...
```
