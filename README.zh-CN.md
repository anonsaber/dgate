# dgate

[English](README.md) | **简体中文**

给 AI 写的代码设两道关，安静跑在 **Claude Code**、**Antigravity**、**Codex CLI**、**Omnigent** 和 **Git** 的后台：

- **第一道关——本地确定性检查，离线运行**：硬规则直接扫 diff，毫秒级出结果，不联网、不要 API Key。注释语言、内嵌单元测试、`@invariant` 锁定的特殊写法，要么过、要么拦。
- **第二道关——Decision 2 语义裁判**：一个独立模型（`gemini-decision-2`）只看 diff 和仓库文档，专抓规则抓不到的：文档没同步、改动和文档矛盾、特殊妥协没留说明、过度设计。

让你把精力留在**想要什么结果**上，不用每轮对话都像监工一样盯着 AI 有没有忘规矩、或者顺手把特殊写法改坏。

## 它帮你解决什么问题

- **AI 聊久了就忘规矩**：聊到二三十轮后，AI 常会忘了开头的约定——顺手在代码里写中文注释、把测试塞进业务文件、改完功能忘了同步文档。`dgate` 会在它交卷前自动帮它盯一眼。
- **AI “好心改坏”特殊写法**：现实项目里总有些因为旧接口、网络或环境怪癖不得不写的“不规范代码”。在上面加一句 `// @invariant: 必须这么写的原因`，以后不管换哪个会话的 AI，动到这块代码都会被拦住，防止被顺手“优化”回标准写法。
- **一份全局规则管所有工具和仓库**：不用每个项目重复设置，也不用在不同 AI 工具间来回同步。发现问题时，`dgate` 直接在后台让 AI 自己修，修完再给你看干净的结果。

## 主要功能

- **本地即时检查（离线可用，不需要 API Key）**
  - 发现源码里新增了不允许语言的注释或命名，立刻指出具体文件和行号让 AI 改掉（默认只允许英文；`comment_languages` 可放行中文/日文/韩文，`punctuation_widths` 控制全角标点。文档、多语言目录和界面文案不受影响）。
  - 发现 AI 把单元测试直接塞进生产代码文件里，引导它放到独立测试文件。
  - 守住 `@invariant` 标记的特殊实现，防止被后续 AI 误改。
- **文档与妥协防忘提醒（默认推荐配置 Key；不填也可纯本地运行）**
  - 仓库里有文档时，自动核对代码改动有没有和文档冲突、或者漏更文档；发现新引入的特殊妥协时，提醒补上 `@invariant` 注释和文档。
  - **安静在后台完成**：由 AI 对照你们刚才的聊天记录自己核对——真漏了就默默补齐，确实是你让它改的就自己写一句理由放行。
  - 不配 Key 也不会报错，会自动退化为纯本地检查；遇到临时性的 Layer 2 接口错误时会自动重试（由 `max_retries`、`retry_backoff_base`、`retry_backoff_max` 控制，默认重试 2 次、退避 5s–10s，均可选配置），全部失败后再降级放行（或配合 `--strict-api` 严格报错）。
- **一份开场提示词，所有工具通用**
  - `bootstrap_prompt` 只写一次（最长 1024 字），接入的每个 AI 工具开会话时自动加载——你喜欢怎么汇报、先讲什么、什么不用讲。默认配置还带一条 `unnecessary_over_engineering` Layer 2 规则，专门拦过度设计。
- **私密项目绝不上传**
  - 在规则文件里写上公司或敏感目录（`local_only_paths`），里面的代码只做本地检查，绝不往任何外部接口发内容。
- **按仓库、按目录灵活调整**
  - 可以在全局规则里按仓库路径单独放宽规则（不往业务仓库塞任何文件）；也可以在仓库里放一份轻量的 `.dgate/project.toml` 做文件夹级例外。
- **自带审计账本（`dgate log`）**
  - 记录存在你的个人状态目录里，不污染业务仓库，也不保存源码内容。随时跑一条 `dgate log --dismissed`，就能抽查 AI 自己放行过哪些提醒、写了什么理由，以及这条理由 dgate 有没有亲自核对过（`evidence=documented(verified)` 表示核对通过，`evidence=<none>(unverified)` 表示只是 AI 的一面之词）。

## 快速开始

**一行命令安装**（Linux/macOS，依赖 `curl` 与 `sha256sum`/`shasum`）：

```bash
curl -fsSL https://raw.githubusercontent.com/anonsaber/dgate/main/install.sh | bash
```

安装脚本会自动下载对应平台的最新版本、校验 SHA-256、把 `dgate` 装进 `PATH`（默认 `~/.local/bin`），在还没有 `~/.config/dgate/config.toml` 时写入一份开箱即用的默认配置（含 `bootstrap_prompt` 与 `unnecessary_over_engineering` Layer 2 规则，绝不覆盖已有配置），再一步步问你要不要接入已检测到的工具（Antigravity、Claude Code、Codex CLI、Git 全局 `pre-push` 钩子）以及是否开启 Layer 2 智能提醒——每一步都可跳过，不会覆盖你的其他设置。如需无人值守安装，可设置 `DGATE_NONINTERACTIVE=y` 及 `DGATE_INSTALL_*` / `DGATE_GEMINI_API_KEY` 环境变量（详见 [`install.sh`](install.sh) 顶部注释）。

**手动安装**（如果你更喜欢自己动手）：

1. **下载 `dgate` 并放到命令目录**：从 GitHub Releases 下载对应平台的二进制文件（支持 macOS arm64/x86_64、Linux arm64/amd64、Windows x86_64），放到 `PATH` 中（例如 `~/.local/bin/dgate`；如需从源码编译，请看 [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md)）。
2. **创建规则文件**：复制 [`examples/config.example.toml`](examples/config.example.toml) 到 `~/.config/dgate/config.toml`（建议执行 `chmod 600 ~/.config/dgate/config.toml`）。
   - **默认推荐**：填上 Google AI Studio 的 Key，开启完整的文档与妥协防忘提醒。Key 放在单独的密钥文件里，不写进 TOML：
     ```sh
     echo 'DGATE_GEMINI_API_KEY=your-key' >> ~/.config/dgate/.env
     chmod 600 ~/.config/dgate/.env
     ```
     shell 或 CI 里导出的 `DGATE_GEMINI_API_KEY` 优先于文件。
   - 如果暂时不想配 Key，也可以留空，本地检查照常生效。
3. **接进你正在用的工具**（`hooks/` 目录里已准备好现成模板）：
   - **Antigravity**：将 [`hooks/antigravity-hooks.json`](hooks/antigravity-hooks.json) 合并到 `~/.gemini/config/hooks.json`
   - **Claude Code**：将 [`hooks/claude-settings.json`](hooks/claude-settings.json) 合并到 `~/.claude/settings.json`
   - **Codex CLI**：将 [`hooks/codex-hooks.json`](hooks/codex-hooks.json) 合并到 `~/.codex/hooks.json`
   - **Omnigent**：参考 [`hooks/omnigent-policy.yaml`](hooks/omnigent-policy.yaml) 接入
   - **Git 推送前检查**：将 [`hooks/git-pre-push.sh`](hooks/git-pre-push.sh) 放到全局 Git 钩子目录

## 平时常用的几个命令

```bash
# 检查当前仓库的改动
dgate

# 先预览会检查什么（不联网、不花额度）
dgate --dry-run

# 翻看最近检查记录，或专门抽查 AI 自己放行的理由
dgate log
dgate log --dismissed --repo .

# 明确放行当前这次改动（记为"未经验证的自我声明"）
dgate --dismiss current --reason "这次改动是我明确要求的"

# 更好：让 dgate 自己核对。只有当 diff 里新增了 @invariant 说明注释、
# 或修改了文档文件时才放行，否则直接拒绝。
dgate --dismiss current --reason "已记录在案" --evidence documented
```

## 精简规则文件示例（`~/.config/dgate/config.toml`）

```toml
# Layer 2 的 API Key 不写在这里，放在单独的密钥文件里：
#   ~/.config/dgate/.env  ->  DGATE_GEMINI_API_KEY=your-google-ai-studio-key
#   chmod 600 ~/.config/dgate/.env
# 不填也能跑本地检查。本文件里的 `api_key` 会被忽略。

# 私密目录：只跑本地检查，绝不向外发送代码
local_only_paths = ["~/work/private", "~/clients/**"]

# 告诉 AI 你习惯的沟通方式（会话开始时自动注入，最多 1024 个非空白字符）
bootstrap_prompt = "汇报结论请说人话，先讲对我的影响和可选方案，不要堆底层术语。"

# 不想要某条内置规则可以直接关掉
#[rules.inline_unit_tests]
#enabled = false
```

更多规则选项（按仓库生效的 `[[scopes]]`、仓库内 `.dgate/project.toml` 文件夹规则、自定义规则及环境变量），可以直接参考 [`examples/config.example.toml`](examples/config.example.toml) 和 [`examples/project.example.toml`](examples/project.example.toml)。

## 延伸阅读

- [`docs/PROMPTS_AND_RULES.zh-CN.md`](docs/PROMPTS_AND_RULES.zh-CN.md) — 提示词与规则使用指南（`bootstrap_prompt`、Layer 2 规则写法、触发时机与优先级）
- [`docs/EVALUATION.zh-CN.md`](docs/EVALUATION.zh-CN.md) — `v2.1.0` 20 场景实测报告（Layer 1 4/4、Layer 2 召回 6/6、正常代码有效零误报，API 中位耗时 987 ms / 1,585 tokens）
- [`docs/FEATURES.md`](docs/FEATURES.md) — 功能清单与边界说明
- [`docs/DESIGN.md`](docs/DESIGN.md) — 详细架构、优先级与技术细节
- [`docs/PAIN_POINTS.md`](docs/PAIN_POINTS.md) & [`docs/SCOPE_REDUCTION.md`](docs/SCOPE_REDUCTION.md) — 为什么这样设计
- [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md) — 从源码编译、交叉编译与运行测试

## 开源协议

MIT — 详见 [`LICENSE`](LICENSE)。
