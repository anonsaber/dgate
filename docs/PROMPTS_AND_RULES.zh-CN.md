# 提示词与规则使用指南

[English](PROMPTS_AND_RULES.md) | **简体中文**

这份指南用直白的话讲清楚 `dgate`（`v2.3.0`）里所有的提示词与规则机制：有哪些地方能写规则、它们什么时候生效、怎么写才不容易误报、多层配置谁覆盖谁，以及一条规矩到底该放在哪。通过 `install.sh` 全新安装时，如果 `~/.config/dgate/config.toml` 还不存在，会自动写入默认的 `bootstrap_prompt` 与 `unnecessary_over_engineering` Layer 2 规则（绝不覆盖已有配置）。

---

## 1. `dgate` 里有哪些提示词入口？（一眼看懂）

`dgate` 有 **2 个可自定义的提示词入口**，外加 **3 类内置的固定提示模板**：

### 可自定义的两个入口

| 入口 | 写在哪里 | 给谁看 | 限制与说明 |
| --- | --- | --- | --- |
| **`bootstrap_prompt`** | **只能**写在全局 `~/.config/dgate/config.toml` | 给你的**主编程 AI** 看（作为会话背景注入） | 硬上限 **1024 个非空白字符**（超出直接退出码 `2` 拦截）。仓库里的 `.dgate/project.toml` 绝不允许覆盖它。 |
| **`[rules.<name>]`** | 全局 `config.toml`、`[[scopes]]`、仓库 `.dgate/project.toml` 或 `[[paths]]` | 给**独立的 Layer 2 裁判模型**（`gemini-decision-2`）看；触发 `VERIFY` 时把 `hint` 转告主 AI | 由 `instructions`、`true_description`、`false_description`、`hint`、`mode`、`enabled` 组成。仅在非 `local_only` 仓库生效。 |

### 内置的固定提示（不可改文案，仅支持开关/参数）
- **Layer 1 本地硬拦截提示（`[dgate] BLOCKED`）**：针对 `non_english_code_or_comments`（非英文注释/标识符）、`inline_unit_tests`（生产文件内嵌单测）、`invariant_protection`（`@invariant` 锁），给出精确的 `文件:行号`。可以开关规则或调整 `comment_languages` / `punctuation_widths`，提示文案本身固定。
- **Layer 2 `VERIFY` 外壳提示**：把命中的规则分数与 `hint` 发给主 AI，并明确提醒它 `dgate` 看不到聊天记录——真漏了就默默修补，确实是用户要求或误报就静默执行 `dgate --dismiss current --reason "..." --evidence <documented|user-requested|false-positive>`。
- **自动 Lint 提醒（`lint_reminder`）**：通过 `lint_reminder = true|false`（或 `--lint-reminder` / `DGATE_LINT_REMINDER`）开关，源码变动时自动附带一行对应技术栈的 linter 提醒（如 `go vet`、`cargo clippy`、`ruff check`、`npm run lint`）。

---

## 2. 各自什么时候触发？为什么时机很重要？

### `SessionStart`（`dgate context` / `dgate hook agy`）
- **做什么**：只在会话刚开始时把 `bootstrap_prompt` 注入一次（Claude Code 在 `/clear` 或 `/compact` 后也会重新注入；Antigravity 由 `dgate hook agy` 输出 `injectSteps[].systemMessage`）。
- **优点**：每轮对话零额外开销、零 API 调用、完全离线可用。
- **局限**：
  - 改了 `bootstrap_prompt` 后，**新开会话**（或 `/clear`/`/compact`）才会生效，当前会话不会立刻变。
  - 它属于主 AI 上下文里的“软提示”，聊到 20–30 轮以后容易被稀释遗忘。

### `Stop` / `git pre-push` / 手动执行 `dgate`
- **做什么**：
  1. **Layer 1 本地检查（0 ms、0 API）**：直接扫当前 diff，命中即退出码 `2`（`BLOCKED`），**永远不会被 `--max-retries` 跳过**。
  2. **Layer 2 云端裁判（`gemini-decision-2`）**：只要仓库不是 `local_only` 且存在生效的语义规则，每次遇到未缓存的 diff 都会全新判断一次。
- **为什么这样设计**：
  - Layer 2 裁判**只看**当前 diff、相关仓库文档和规则本身，**完全不看聊天记录**。
  - 因为每次都是干净重启，所以**永远不会像长对话那样“聊久了就忘规矩”**。
  - **稳定性与重试**：遇到任何 Layer 2 接口失败（网络错误、单次 `--timeout` 超时、非 2xx HTTP 状态码、响应解析失败、API 策略拦截），都会按 `max_retries`（默认 `2`，即最多尝试 3 次）自动重试，重试间隔采用指数退避（`retry_backoff_base` 默认 `5.0` 秒，`retry_backoff_max` 默认 `10.0` 秒）。全部重试失败后默认 **fail-open**（日志记为 `fail_open`、退出码 `0`、不写入通过缓存），不卡死本地开发；在 CI 中加 `--strict-api` 可改为严格报错（记为 `error`、退出码 `1`）。

---

## 3. 怎么写出不爱误报的 Layer 2 规则？

每条 `[rules.<name>]` 都会被 `gemini-decision-2` 独立打出一个 `0~1` 的风险概率（`noul`）；只要 `>= threshold`（默认 `0.75`），就会触发 `[dgate] VERIFY`。

### 关键字段
- **`instructions`**（自定义规则必填）：针对 `GIT DIFF`（及 `REPOSITORY DOCS`）提出一个明确的“是/否”问题。
- **`true_description`**：什么情况算“真违规”。
- **`false_description`**（**防误报最关键**）：什么情况是**允许的、不应该报**。
- **`hint`**：触发时给主 AI 看的简短处理建议。
- **`mode`**：`"all"`（自定义规则默认值，所有非 `local_only` 仓库都跑）或 `"with_docs"`（3 条内置云端规则默认值，仅仓库有文档时跑）。
- **`enabled`**：设为 `false` 可全局、按仓库或按目录关掉该规则。

> **微调 3 条内置云端规则**：`doc_or_spec_contradiction`、`doc_drift_needs_update`、`undocumented_workaround_or_deviation` 均支持只覆盖部分字段——不写 `instructions`、只改 `mode = "all"`、`enabled = false` 或 `hint`，就会保留内置的判断标准；如果写了 `instructions`，则会替换为你的新问题定义。

### 避坑核心：一定要把“允许什么”写进 `false_description`
裁判模型看不到你的对话上下文，如果规则写得太笼统，很容易把正常的防御性代码当成违规。因此 `false_description` 里务必明确放行：**输入校验、错误处理、安全检查、必要测试和合理的模块化拆解**。

### 可直接复制使用的示例（`~/.config/dgate/config.toml`）

#### 示例 1：防止过度设计与重复造轮子（全新安装默认启用）
```toml
[rules.unnecessary_over_engineering]
mode = "all"
instructions = "Does the GIT DIFF introduce obvious over-engineering or reinvent the wheel where existing helpers, stdlib/native features, or a popular maintained open-source library should be used?"
true_description = "Adds single-use abstractions, unused layers/hooks, or hand-rolled common infrastructure (JSON/TOML/YAML parsing or serialization, hashing/HMAC/PBKDF2/Base64 or other cryptography, SemVer parsing, HTTP protocol handling, CLI argument parsing, UUID generation) where existing helpers, stdlib/native features, or a popular maintained library should be used, without an @invariant in the diff documenting a concrete constraint that forbids the library."
false_description = "Minimal direct code, necessary validation, error handling, security, dedicated tests, needed modularity, use of existing helpers/stdlib/popular maintained libraries, or hand-rolled code whose diff carries an @invariant documenting a concrete constraint (for example supply-chain audit, offline build, or single-file distribution) that forbids using a library."
hint = "Build with building blocks: replace hand-rolled common infrastructure with existing helpers, stdlib/native features, or a popular maintained library, or document the forbidding constraint with @invariant (never cut validation, error handling, or security)."
```

#### 示例 2：优先真实端到端测试，避免脆弱 Mock（默认配置中以注释形式提供，按需取消注释）
```toml
[rules.prefer_real_e2e_over_mocks]
mode = "all"
instructions = "Does the GIT DIFF replace or bypass real end-to-end verification with brittle mocks or stubs?"
true_description = "Tests mock out core integration paths instead of exercising real end-to-end behavior."
false_description = "Tests exercise real end-to-end flows or only mock unavoidable external network boundaries."
hint = "Prefer real end-to-end verification over brittle mocks for core integration paths."
```

---

## 4. 四层作用域与覆盖优先级

规则从大到小逐层合并，越具体优先级越高：

```text
内置默认值
  → 1. 全局 [rules.*]                （~/.config/dgate/config.toml）
    → 2. 全局 [[scopes]]             （~/.config/dgate/config.toml，按仓库路径匹配，后写的覆盖先写的）
      → 3. 仓库 [rules.*]            （<repo>/.dgate/project.toml）
        → 4. 仓库 [[paths]]          （<repo>/.dgate/project.toml，按改动文件路径匹配）
```

几个容易踩坑的细节：
- **目录级 Layer 2 规则**（`.dgate/project.toml` 里的 `[[paths]]`）：只有当本次 diff 里**至少有一个改动文件**命中 `match` 时，该规则才会被激活。
- **列表型字段是“整体替换”，不是追加合并**：`comment_languages` 和 `punctuation_widths` 在下层重新设置时会直接替换上层列表（仓库配置替换继承列表时，`dgate` 会在 stderr 给出提示）。
- **安全边界（项目白名单）**：`<repo>/.dgate/project.toml` **只允许**写 `lint_reminder`、`[rules.<name>]` 和 `[[paths]]`。任何敏感或全局传输/耗时配置（`bootstrap_prompt`、`api_key`、`endpoint`、`model`、`local_only_paths`、`local_only`、`log_file`、`log_enabled`、`log_max_bytes`、`threshold`、`max_tokens`、`timeout`、`max_retries`、`retry_backoff_base`、`retry_backoff_max`、`allow_project_config`、`scopes`）在项目文件里都会被直接忽略并在 stderr 发出警告，防止陌生仓库篡改你的全局安全设定。

---

## 5. 一条规矩该放在哪里？（快速决策表与自检）

| 你想约束什么 | 推荐放哪里 | 原因 |
| --- | --- | --- |
| 沟通风格、汇报语言、结论呈现方式、通用工作习惯 | **`bootstrap_prompt`**（全局 `config.toml`） | 开局就告诉主 AI 怎么跟你说话，零 API 成本。 |
| 确定性红线（源码英文注释/命名、禁止把单测塞进业务文件、`@invariant` 防误改锁） | **Layer 1 内置规则** | 0 ms、零误报、精确到 `文件:行号`，永不被 `--max-retries` 放过。 |
| 容易在长对话里忘掉的语义规范（文档同步、妥协补注释、避免脆弱 Mock、防止过度设计） | **Layer 2 `[rules.<name>]`** | 独立裁判每次全新审 diff，完全不受长对话遗忘影响。 |
| 单个仓库或特定文件夹的例外/专项检查 | **`[[scopes]]`**（不污染仓库）或 **`.dgate/project.toml` `[[paths]]`** | 保持全局规则干净，又能在局部精准放宽或加严。 |

### 两条立即可用的自检命令

```bash
# 1. 检查当前会注入给主 AI 的 bootstrap_prompt 内容，并校验是否超出 1024 字符上限
dgate context

# 2. 预览当前仓库 diff 会激活哪些 Layer 1 / Layer 2 规则（不调 API、不改状态）
dgate --dry-run
```
