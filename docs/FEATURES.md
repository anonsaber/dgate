# dgate 实质功能清单（减法后目标态）

> 本文档剥离概念包装，只记录减法重构后 `dgate` 实际提供的核心能力与明确边界，作为功能收敛与防膨胀的基准。  
> 配套文档：[`PAIN_POINTS.md`](PAIN_POINTS.md)（核心痛点） | [`SCOPE_REDUCTION.md`](SCOPE_REDUCTION.md)（减法与演进方向） | [`DESIGN.md`](DESIGN.md)（当前实现）。

---

## 一、4 个核心功能

### 1. 本地确定性硬拦截（Layer 1：0ms、0 API、精确 `file:line`）

直接扫描 `git diff` 变更/新增行，跳过 lockfile、构建目录与二进制文件；命中即在后台硬拦（exit `2`）并精确报出 `file:line` 与原文片段，零误报、零网络依赖：

1. **源码英文规范（`non_english_code_or_comments`）**  
   拦截源码新增行中的非英文标识符、注释或 docstring（自动放过 Markdown 文档与常见 i18n 文案路径）。
2. **禁止生产代码内联单测（`inline_unit_tests`）**  
   拦截生产源码中新增的内联测试块（如 Rust `#[cfg(test)]` 等），引导将必要测试放在独立测试文件并优先真实 E2E。
3. **`@invariant` 非标准实现防篡改硬锁**  
   针对受现实环境制约而必须采用的非常规写法，在代码正上方贴身标注（如 `// @invariant(real-world): <原因>`）。只要 diff 擅自修改或删除该标记或其紧邻受保护代码块，立即 0ms 硬拦，防止后续会话的 AI 出于“最佳实践”惯性好心改崩系统（仅在确认用户明确要求解除约束时配合 `--dismiss` 放行）。

---

### 2. 后台静默语义防忘（Layer 2：`gemini-decision-2`，~400ms、可关闭）

定位为**廉价烟雾报警器**，而非盲盒代码裁判。仅在未命中隐私隔离且存在待查语义规则时调用；无文档且无自定义规则时直接跳过云端请求：

- **仅保留静态工具查不出来的 3 类契约**：
  1. **文档/规范漂移**（`doc_drift_needs_update`、`doc_or_spec_contradiction`）：仅在仓库命中相关文档时启用；
  2. **新引入的非标准妥协未留痕**（`undocumented_workaround_or_deviation`）：提醒为新引入的 hack/偏离补齐贴身 `@invariant` 注释与文档，使其纳入功能 1 的硬锁保护；
  3. **用户自定义语义规则**（`[rules.<name>]`）：例如防敷衍 mock（`prefer_real_e2e_over_mocks`）。
- **静默自查闭环（绝不弹窗打扰人）**：  
  命中后不向人类弹审批菜单，也不无理由逼迫修改代码，而是向主 AI 输出后台 `VERIFY` 提醒：
  - 确系遗漏 → 主 AI 默默补齐后再交付；
  - 确系误报或用户明确要求 → 主 AI 静默执行 `dgate --dismiss <diff_hash> --reason "<简洁理由>"` 放行。
- **可解耦替换**：无 API Key、断网或云端停服时自动退化为纯本地 Layer 1；后续可按需替换为任意低延迟模型后端。

---

### 3. 跨 Agent 单点配置、隐私隔离与仓库/文件夹级规则

- **单一真相源（`~/.config/dgate/config.toml`）**：统一管理所有规则开关、自定义规则、语义阈值与用户画像，一次修改即在 **Claude Code、Antigravity（`dgate hook agy`）、Codex CLI、Omnigent、Git `pre-push`** 全部生效，无需在各工具或各仓库重复维护 `AGENTS.md`。
- **隐私隔离（`local_only_paths`）**：支持按目录路径/glob 配置敏感或公司仓库，命中后强制纯本地运行 Layer 1，**绝不外发任何 diff**。
- **零侵入仓库作用域（`[[scopes]]`）**：在全局 `config.toml` 按仓库路径（支持 `~`、目录前缀、`/**`、glob 及软链）定制 `local_only`、`lint_reminder`、`threshold` 与规则开关，无需往业务仓库落盘任何文件。
- **安全白名单项目配置（`<repo>/.dgate/project.toml` + `[[paths]]`）**：单文件支持仓库级与文件夹级规则（`dir/**`、`**/*.ext`、`dir/*`、`*.ext`），支持 `ignore = true`（默认仍保留 `@invariant` 保护）；通过独立白名单结构体严格禁止覆盖 `api_key`、`endpoint`、`local_only*`、`log_*`、`threshold` 等全局安全项，并可用 `allow_project_config = false` 一键全局关闭。

### 4. 无业务侵入的全局审计日志与 `dgate log`

- **独立状态目录（零仓库污染）**：默认以单行 JSONL 追加写入 `$XDG_STATE_HOME/dgate/events.jsonl`（未设置时为 `~/.local/state/dgate/events.jsonl`），目录权限 `0700`、文件 `0600`，超 `log_max_bytes`（默认 5MB）自动轮转 `.1`，任何写日志失败均静默降级、绝不影响退出码或 `stdout`。
- **仅记元数据、严禁落盘源码**：`layer1_hits` 只记录 `{rule, file, line}`（不落源码 snippet），`error` 自动脱敏 `api_key`。
- **随时抽查**：`dgate log` 支持 `--limit`、`--dismissed`（一键抽查 AI 自辩放行理由）、`--repo <path|.>`、`--status`、`--json`。

### 5. 防死循环与本地缓存（`.git/.dgate_cache.json`）

- 缓存文件保存在 `.git/` 内部，不污染工作区 `git status`；
- 相同 diff 通过或被 `--dismiss` 后，后续检查 0ms 直接放行；
- 同一 diff 连续命中达到 `--max-retries` 上限时自动兜底放行，绝不将 Agent 卡死在 Hook 循环中。

---

## 二、2 个零成本小辅助（均可关闭）

5. **统一用户画像注入（`dgate context`）**  
   在 `SessionStart` 阶段零 API 注入 `config.toml` 中的 `userinfo`（硬性限制 ≤512 非空白字符），免去在不同 Agent 中重复交代沟通风格。
6. **按语言栈的静态检查提醒（`lint_reminder`）**  
   检测到源码改动时，按文件后缀零成本提示运行对应静态检查（如 `go vet` / `cargo clippy` / `ruff check` / `npm run lint`）；仅改文档时不打扰。

---

## 三、明确不提供的功能（防范围蔓延红线）

- ❌ **不抓逻辑 bug、空指针、安全漏洞或 API 签名破坏**（交还确定性编译器与真实 E2E 测试）；
- ❌ **不向人类弹出灰色区 1/2/3 技术审稿菜单**（所有 AI 纪律问题均在后台闭环消化，不抢占人类注意力）；
- ❌ **不做重型多模型审查流水线**（保持纯 Go 单静态二进制、低冷启、零重依赖）。

---

## 四、配置速览（`~/.config/dgate/config.toml`）

```toml
# 敏感/公司仓库目录：强制纯本地运行（只跑 Layer 1，零外发）
local_only_paths = ["~/Work/*"]

# Google AI Studio Key（GEMINI_API_KEY 环境变量优先；均未配置则自动纯本地运行）
#api_key = ""

# 语义层触发后台 VERIFY 的阈值（默认 0.75）
#threshold = 0.75

# SessionStart 注入的用户画像（硬限 512 非空白字符）
userinfo = "我是 vibe coding 用户，请用平实的语言汇报结论。"

# 按需关闭任意内置规则
#[rules.non_english_code_or_comments]
#enabled = false

#[rules.inline_unit_tests]
#enabled = false

# 自定义跨仓库语义规则
[rules.prefer_real_e2e_over_mocks]
mode = "all"
instructions = "Does the GIT DIFF replace or bypass real end-to-end verification with brittle mocks or stubs?"
hint = "Prefer real end-to-end verification over brittle mocks for core integration paths."
```

---

## 五、功能生命周期预期（随模型变强）

| 层级 | 模块 | 长期生命力 |
| :--- | :--- | :--- |
| **长期稳固** | Layer 1 本地硬拦截 + `@invariant` 防篡改硬锁 + 跨 Agent 单点配置 | 解决的是确定性护栏、现实私有约束与跨厂商壁垒，模型越强价值越稳固 |
| **中期有效 / 可插拔** | Layer 2 云端语义防忘提醒（`gemini-decision-2`） | 当前高性价比对抗长对话遗忘；未来若主模型足够自觉，可随时关闭且不影响核心功能 |
