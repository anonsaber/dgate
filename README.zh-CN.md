# dgate

[English](README.md) | **简体中文**

给 AI 写的代码设两道**由你自定义**的关，安静跑在 **Claude Code**、**Antigravity**、**Codex CLI**、**Omnigent** 和 **Git** 的后台：

- **第一道关——本地确定性检查，离线运行**：毫秒级直接扫 diff，不联网、不要 API Key（`@invariant` 防误改硬锁，以及可随时开关/修改的起步预设，如注释语言与内嵌单测检查）。
- **第二道关——Decision 2 语义裁判（可选）**：独立模型（`gemini-decision-2`）只看当前 diff 和仓库文档，专抓静态规则抓不到的：文档没同步、改动和文档矛盾、未留说明的特殊妥协，以及你自定义的任意语义规则。

**规则由你来定，`dgate` 负责让 AI 真正记住并遵守**（*确定性优先、语义补位、静默闭环*）。`dgate` 不强加任何作者的代码洁癖，而是给你一个统一的地方执行**你自己的**开发约定、守住**你自己的** `@invariant` 决策，并在后台静默处理偏离。

---

## 为什么做 `dgate`——以及它明确不做什么

就算前沿编程模型越来越强，有三个现实痛点也不会自动消失：

1. **长对话忘规矩**：写在 `AGENTS.md` / `CLAUDE.md` 里的个人习惯，聊到二三十轮或上下文压缩后很容易被忘掉。
2. **“好心优化”改坏真实妥协**：为了兼容旧代理、怪接口或特殊环境写下的“不规范代码”，换个会话常被 AI 顺手重构回“标准但会挂”的写法。
3. **多工具、多仓库规则割裂**：在 Claude Code、Antigravity、Codex CLI 和几十个仓库间重复维护同一套规则，成本极高。

**明确的非目标（Non-Goals）**（详见 [`docs/PAIN_POINTS.md`](docs/PAIN_POINTS.md) 与 [`docs/SCOPE_REDUCTION.md`](docs/SCOPE_REDUCTION.md)）：
- **不拿弱裁判抓逻辑 Bug**：代码正确性交给编译器、类型检查、Linter 和真实端到端测试；`dgate` 绝不让缺乏上下文的小模型乱猜 Bug、反过来卡住强模型。
- **不弹人工审批菜单**：没有打断思路的 `1/2/3` 灰色弹窗，`dgate` 在后台直接和 AI 沟通解决。
- **不装作能读心**：`dgate` 看不到你的聊天记录；Layer 2 提示语义风险时，会明确让拥有完整上下文的主 AI 自己核对，决定修复还是 `--dismiss`。

---

## 工作流程（什么时候触发）

```text
SessionStart 钩子  ──▶  dgate context / dgate hook agy（纯离线、不调 API）
                        会话开始时注入一次 bootstrap_prompt（上限 1024 非空白字符）。

AI 正常写代码      ──▶  ……（每轮对话零额外开销）……

Stop 钩子 /        ──▶  dgate 在后台静默检查当前 git diff：
git pre-push             1. Layer 1（本地离线、不调 API）：确定性规则 + @invariant 防误改硬锁。
                            命中即退出码 2（BLOCKED），给出精确文件与行号，永不自动跳过。
                         2. Layer 2（可选，约 1 秒）：检查文档漂移、未记录的妥协与你的自定义语义规则。
                            命中退出码 2（VERIFY），交由主 AI 后台自查。

AI 后台闭环        ──▶  真漏了就默默改好，或执行 `dgate --dismiss current --reason "..." --evidence ...`
                        再回复你。相同的已通过/已放行 diff 走缓存直接放行。
```

---

## 和现有工具的区别与配合

| 工具 | 触发时机 | 最擅长拦什么 | 解决不了什么 |
| --- | --- | --- | --- |
| **`AGENTS.md` / `CLAUDE.md`** | 会话上下文 | 项目约定、架构背景 | 聊久了容易淡忘；每个仓库都要单独维护 |
| **`pre-commit` / Linters** | 提交时 / 手动 | 格式、语法、静态规范 | 拦不住会话中途跑偏；看不懂文档漂移或 `@invariant` 意图 |
| **CI** | Push / PR 后 | 全量编译、集成与 E2E 测试 | 反馈慢；防止不了本地开发过程中的规则漂移 |
| **`dgate`** | `SessionStart`、`Stop`、`pre-push` | 跨工具统一离线 `@invariant` 硬锁 + 本地规则 + 每次全新审 diff 的语义检查 | 不替代编译器、Linter 或测试套件，而是互补 |

---

## Layer 2 是什么、费用与隐私边界（完全透明）

- **Layer 1 100% 本地离线**：**不需要 API Key**，零网络请求。
- **Layer 2 实际调用什么**：可选的语义检查，使用 Google AI Studio 的 **`gemini-decision-2`（Decisions API）**——零输出 token（中位延迟约 1 秒）、并行输出每条规则的概率分数，**免费额度即可用**（免费档 `50,000 TPM`，`dgate` 默认单次上限 `37,500` tokens）。Key 申请地址：`https://aistudio.google.com/apikey`。
- **开启 Layer 2 时会发出什么数据**：仅把**当前 git diff 与匹配到的仓库文档片段**发送给 `generativelanguage.googleapis.com`。
- **硬隐私保障**：
  - 命中 `local_only_paths` 的私密/公司仓库**只跑 Layer 1**，绝不发起任何外部请求。
  - 没有文档且未启用 `mode = "all"` 规则的仓库，直接跳过 Layer 2，不调 API。
  - API Key 只放在 `~/.config/dgate/.env`（`chmod 600`）或环境变量 `DGATE_GEMINI_API_KEY`，绝不写入 `config.toml` 或业务仓库。
  - 审计日志 `dgate log` 存在仓库之外（`~/.local/state/dgate/events.jsonl`，`0600`），**只记元数据，绝不保存源码或密钥**。
  - Layer 2 遇到临时网络/接口异常会自动重试（默认 `max_retries = 2`，退避 `5s`–`10s` 可配），全部失败默认 **fail-open**（退出码 `0` 不卡死本地开发；CI 可加 `--strict-api` 严格报错）。

---

## 这是你的规则本，不是作者的洁癖

`dgate` 是一个**规则引擎**，不是强加某种编码风格的工具。开箱附带的检查（注释语言、生产文件内嵌单测、文档漂移、以及起始模板里的 `unnecessary_over_engineering`）全都只是**可选的起始预设**，没有任何一条是强制的：
- **一键关闭任意预设**：`[rules.<name>] enabled = false`
- **按团队习惯放开语言**：`comment_languages = ["zh", "ja", "ko"]`（或 `"cjk"`），并用 `punctuation_widths` 控制全角/半角标点
- **写你自己的语义规则**：随时用 `[rules.<name>]` 定义你的关注点，也可以直接删改或替换所有起始预设（详见 [`docs/PROMPTS_AND_RULES.zh-CN.md`](docs/PROMPTS_AND_RULES.zh-CN.md)）
- **按仓库零侵入覆盖**：在全局 `~/.config/dgate/config.toml` 里写 `[[scopes]]`，不用往业务仓库加任何文件
- **按文件夹精细控制**：可选 `<repo>/.dgate/project.toml` 配合 `[[paths]]`（严格白名单——陌生仓库绝无法篡改 `bootstrap_prompt`、`local_only_paths`、`api_key`、`endpoint` 或超时配置）

---

## 真实拦截与审计输出示例

**Layer 1 `BLOCKED`（`@invariant` 硬锁，本地离线、不调 API）：**
```text
[dgate] BLOCKED (Layer 1 local check: 1 issue(s) | diff=a1b2c3d4e5f67890)
  - internal/retry/backoff.go:14 [invariant_protection] // @invariant: Do not replace custom backoff loop with ticker; kernel timers drift under suspend.
    hint: Protected real-world non-standard implementation marked with @invariant; do not refactor it unless explicitly instructed by the user.
  INVARIANT LOCK: This is a real-world non-standard implementation protected by @invariant.
  NEVER refactor it for "best practices" or "code cleanliness".
  Only if the user explicitly asked to lift or change this constraint may you run: dgate --dismiss current --reason "<brief reason>" --evidence user-requested
```

**Layer 2 `VERIFY`（后台提醒主 AI 自查，约 1 秒）：**
```text
[dgate] VERIFY (1 rule(s) >= 0.75 | mode=with_docs | 1771 tok | 1187 ms | attempt 1/2 | diff=9f8e7d6c5b4a3210)
  - unnecessary_over_engineering: P(risk)=0.976 (conf=0.98) -> Simplify unnecessary abstractions and avoid reinventing the wheel...
  diff files: internal/billing/datefmt.go
  docs checked: README.md, docs/SPEC.md
  AGENT ACTION (silent background self-check):
    - dgate cannot see conversation history or the user's original intent.
    - Verify against your full context: if docs were genuinely missed or a newly introduced non-standard workaround lacks an @invariant rationale comment and doc entry, fix it silently.
    - If this is a false positive or was explicitly requested by the user, do NOT blindly edit code; silently run:
        dgate --dismiss current --reason "<brief reason>" --evidence <documented|user-requested|false-positive>
```

**审计账本（`dgate log --dismissed`）：**
```text
2026-12-26T10:12:04Z  acme-billing  dismiss  dismissed  reason="legacy proxy documented"  evidence=documented(verified)
2026-12-26T10:15:31Z  acme-billing  dismiss  dismissed  reason="user asked for timeout change"  evidence=user-requested(unverified)
2026-12-26T10:18:09Z  acme-billing  dismiss  rejected  reason="added docs"  evidence=documented(rejected)
```

> **实测基线（`v2.1.0`）**：在针对真实 `gemini-decision-2` 接口的 20 场景实测中，Layer 1 **4/4** 命中，Layer 2 真实违规召回 **6/6**（得分 `0.931–0.996`），正常代码**有效零误报**，Layer 2 中位延迟 **987 ms**（中位 **1,585** 输入 tokens）。完整明细与局限说明见 [`docs/EVALUATION.zh-CN.md`](docs/EVALUATION.zh-CN.md)。

---

## 快速开始

**一行命令安装**（Linux/macOS，依赖 `curl` 与 `sha256sum`/`shasum`）：

```bash
curl -fsSL https://raw.githubusercontent.com/anonsaber/dgate/main/install.sh | bash
```

安装脚本会自动校验 SHA-256、把 `dgate` 装进 `~/.local/bin`，在还没有 `~/.config/dgate/config.toml` 时写入一份**可自由编辑的起始模板**（任何预设都可随时修改、替换或删除，且绝不覆盖已有文件），并一步步引导接入已检测到的 AI 工具（Antigravity、Claude Code、Codex CLI、Git 全局 `pre-push`）和可选的 Layer 2 Key。无人值守安装可设 `DGATE_NONINTERACTIVE=y` 与 `DGATE_INSTALL_*` / `DGATE_GEMINI_API_KEY`（见 [`install.sh`](install.sh)）。

**手动安装**：

1. 从 GitHub Releases 下载对应平台的二进制文件（或参考 [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md) 从源码编译），放到 `PATH` 中。
2. 复制 [`examples/config.example.toml`](examples/config.example.toml) 到 `~/.config/dgate/config.toml`（`chmod 600`）。如需开启 Layer 2，把 Google AI Studio Key 写入独立的 `~/.config/dgate/.env`：
   ```sh
   echo 'DGATE_GEMINI_API_KEY=你的Key' >> ~/.config/dgate/.env
   chmod 600 ~/.config/dgate/.env
   ```
3. 按需接入对应工具的模板（`hooks/`）：
   - **Antigravity**：[`hooks/antigravity-hooks.json`](hooks/antigravity-hooks.json) → `~/.gemini/config/hooks.json`
   - **Claude Code**：[`hooks/claude-settings.json`](hooks/claude-settings.json) → `~/.claude/settings.json`
   - **Codex CLI**：[`hooks/codex-hooks.json`](hooks/codex-hooks.json) → `~/.codex/hooks.json`
   - **Omnigent**：[`hooks/omnigent-policy.yaml`](hooks/omnigent-policy.yaml)
   - **Git（`pre-push`）**：[`hooks/git-pre-push.sh`](hooks/git-pre-push.sh) → 全局 Git hooks 目录

## 常用命令

```bash
dgate                                                               # 检查当前仓库改动
dgate --dry-run                                                     # 预览生效规则（不调 API）
dgate context                                                       # 预览 SessionStart 注入的 bootstrap_prompt
dgate log --dismissed --repo .                                      # 抽查 AI 放行记录及核验状态
dgate reconfigure --force --force                                   # 删除 config.toml 并重写默认配置（不碰 .env）
dgate --dismiss current --reason "已补充说明" --evidence documented  # 可核验放行（要求 diff 含 @invariant 或文档修改）
dgate --dismiss current --reason "用户明确要求" --evidence user-requested  # 记录为未核验自我声明
```

## 精简配置示例（`~/.config/dgate/config.toml`）

```toml
# 私密仓库：只跑 Layer 1 本地检查，绝不上传 diff
local_only_paths = ["~/work/private", "~/clients/**"]

# 所有已接入的 AI 工具在会话开始时自动加载（上限 1024 非空白字符）
bootstrap_prompt = "汇报结论请说人话，先讲对我的影响、可选方案（优缺点）和你的推荐，不要堆底层术语。"

# 按你自己的习惯调整或关闭任意起始预设
[rules.non_english_code_or_comments]
comment_languages = ["zh", "ja", "ko"]   # 或直接 enabled = false

[rules.inline_unit_tests]
enabled = false                          # 例如习惯 Rust 风格的同文件测试时关闭

# 添加你自己的 Layer 2 语义规则
[rules.no_raw_sql_concat]
mode = "all"
instructions = "Does the GIT DIFF build SQL queries by string concatenation with user input?"
true_description = "SQL query string concatenates variables instead of using parameterized placeholders."
false_description = "Uses parameterized queries, query builders, or constant SQL strings."
hint = "Use parameterized SQL placeholders instead of string concatenation."
```

完整配置项请参考 [`examples/config.example.toml`](examples/config.example.toml) 与 [`examples/project.example.toml`](examples/project.example.toml)。

## 延伸阅读

- [`docs/PROMPTS_AND_RULES.zh-CN.md`](docs/PROMPTS_AND_RULES.zh-CN.md) — 提示词与规则使用指南（`bootstrap_prompt`、Layer 2 规则写法、触发时机与优先级）
- [`docs/EVALUATION.zh-CN.md`](docs/EVALUATION.zh-CN.md) — `v2.1.0` 20 场景实测报告（完整得分、延迟与局限说明）
- [`docs/FEATURES.md`](docs/FEATURES.md) — 功能清单与边界说明
- [`docs/DESIGN.md`](docs/DESIGN.md) — 详细架构、优先级与技术细节
- [`docs/PAIN_POINTS.md`](docs/PAIN_POINTS.md) & [`docs/SCOPE_REDUCTION.md`](docs/SCOPE_REDUCTION.md) — 为什么这样设计
- [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md) — 从源码编译、交叉编译与运行测试

## 开源协议

MIT — 详见 [`LICENSE`](LICENSE).
