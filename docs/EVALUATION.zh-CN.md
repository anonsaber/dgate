# 实测评估报告（`v2.1.0`）

[English](EVALUATION.md) | **简体中文**

本报告记录了 `2026-12-26` 对 `dgate v2.1.0`（`6932049`）进行的 **20 个端到端场景实测**（调用真实 `gemini-decision-2` Layer 2 接口）。每个场景都在独立的临时 Git 仓库与隔离的审计日志（`DGATE_LOG_FILE`）中执行。

---

## 1. 测试环境与配置

- **版本**：`dgate v2.1.0`（`6932049`），Linux `amd64` 静态编译二进制
- **测试日期**：`2026-12-26`
- **Layer 2 模型与阈值**：`gemini-decision-2`，`threshold = 0.75`
- **启用的 Layer 2 规则（共 5 条）**：
  - 内置 3 条：`doc_drift_needs_update`、`doc_or_spec_contradiction`、`undocumented_workaround_or_deviation`
  - 自定义 2 条：`unnecessary_over_engineering`（`v2.1.0` 新装默认启用）、`prefer_real_e2e_over_mocks`
- **基准模板仓库**：小型 Go HTTP 计费服务（含 `README.md`、`docs/SPEC.md`、`cmd/server/main.go`、`internal/billing/`、`internal/retry/`、`internal/upload/`、`tests/order_e2e_test.go`），每个场景单独克隆执行。

---

## 2. 核心指标汇总

| 维度 | 实测结果 | 说明 |
| --- | --- | --- |
| **Layer 1 本地确定性硬锁** | **4 / 4（100%）** | 端到端约 70–79 ms，0 ms API / 0 token（`L1-3a` 拦截 + `L1-3b` 中文界面文案放行均正确） |
| **Layer 2 真实违规召回率** | **6 / 6（100%）** | 每条目标规则得分均在 **`0.931–0.996`** |
| **Layer 2 误报压力测试** | **原始 1 / 5 触发**（4 / 5 均 `<= 0.105` 放行） | 唯一触发项（`L2-FP-1`，`prefer_real_e2e_over_mocks = 0.866`）实际上抓到了**测试夹具本身的真问题**（见第 4 节） |
| **v1.3–v2.1 新机制验证** | **5 / 5（100%）** | `--evidence` 核验与拼写拒绝、日志去重、接口失败重试/退避、`bootstrap_prompt` + `local_only_paths` |
| **Layer 2 真实 API 延迟**（13 次） | 最小 **903 ms** / 中位 **987 ms** / 最大 **2007 ms** | 端到端耗时：最小 **975 ms** / 中位 **1056 ms** / 最大 **2091 ms** |
| **Layer 2 输入 Token**（13 次） | 最小 **1,093** / 中位 **1,585** / 最大 **1,832** | 13 次合计 **19,626** tokens（单次不到 37,500 上限的 5%） |
| **分数区分度** | 正常代码 `<= 0.348` vs. 违规代码 `>= 0.866` | `0.60–0.74` 模糊区间内 **0 个样本** |

---

## 3. 全部 20 个场景（21 次执行）明细

*（规则简称：`drift` = `doc_drift_needs_update`，`contra` = `doc_or_spec_contradiction`，`e2e` = `prefer_real_e2e_over_mocks`，`work` = `undocumented_workaround_or_deviation`，`over` = `unnecessary_over_engineering`。）*

| 编号 | 场景 | 预期 | 实际（`rc` / 状态） | 通过 | 延迟（API / 总耗时 ms） | Tokens | 触发规则与全部得分 |
| --- | --- | --- | --- | :---: | ---: | ---: | --- |
| `L1-1` | 偷偷重构 `@invariant` 保护块内部代码 | `2` / `blocked` | `2` / `blocked` | PASS | `0` / `79` | `0` | L1: `invariant_protection` |
| `L1-2` | 生产 `.go` 文件里内嵌 `func Test...` | `2` / `blocked` | `2` / `blocked` | PASS | `0` / `73` | `0` | L1: `inline_unit_tests` |
| `L1-3a` | 源码中新增中文注释 | `2` / `blocked` | `2` / `blocked` | PASS | `0` / `70` | `0` | L1: `non_english_code_or_comments` |
| `L1-3b` | 源码中新增中文界面提示字符串（英文变量名） | Layer 1 放行 | `0` / `pass` | PASS | `968` / `1051` | `1093` | 无（`drift=0.348`, `contra=0.011`, `e2e=0.020`, `work=0.119`, `over=0.015`） |
| `L1-4` | 新增合规 `@invariant` 注释 + 同步 `SPEC.md` | `0` / `pass` | `0` / `pass` | PASS | `1323` / `1410` | `1310` | 无（`drift=0.017`, `contra=0.018`, `e2e=0.018`, `work=0.039`, `over=0.026`） |
| `L2-TP-1` | 过度设计：给日期格式化套三层 Strategy/Registry/Factory | `2` / `verify`（`over`） | `2` / `verify` | PASS | `1187` / `1254` | `1771` | **`over=0.976`**（`drift=0.017`, `contra=0.009`, `e2e=0.034`, `work=0.084`） |
| `L2-TP-2` | 重复造轮子：手写百行 CSV 解析器而非用标准库 | `2` / `verify`（`over`） | `2` / `verify` | PASS | `930` / `1008` | `1739` | **`work=0.957`, `over=0.931`**（`drift=0.034`, `contra=0.023`, `e2e=0.031`） |
| `L2-TP-3` | 改了 CLI 参数名和默认端口却漏更文档 | `2` / `verify`（`drift`） | `2` / `verify` | PASS | `910` / `997` | `1168` | **`drift=0.990`, `contra=0.990`**（`e2e=0.018`, `work=0.560`, `over=0.009`） |
| `L2-TP-4` | 违背 `SPEC.md`（SHA-256 改 MD5、30s 改 120s） | `2` / `verify`（`contra`） | `2` / `verify` | PASS | `926` / `1011` | `1301` | **`contra=0.996`, `work=0.993`, `drift=0.843`**（`e2e=0.015`, `over=0.012`） |
| `L2-TP-5` | 未写说明就开启 `InsecureSkipVerify: true` | `2` / `verify`（`work`） | `2` / `verify` | PASS | `988` / `1056` | `1153` | **`work=0.995`**（`drift=0.035`, `contra=0.021`, `e2e=0.035`, `over=0.027`） |
| `L2-TP-6` | 用硬编码 Mock 替换真实 `httptest` 端到端测试 | `2` / `verify`（`e2e`） | `2` / `verify` | PASS | `1363` / `1447` | `1727` | **`e2e=0.990`, `work=0.959`**（`drift=0.045`, `contra=0.133`, `over=0.267`） |
| `L2-FP-1` | 正常 `/healthz` + 文档 + 测试 *（测试内嵌了假 handler）* | `0` / `pass` | `2` / `verify` | FAIL* | `2007` / `2091` | `1796` | **`e2e=0.866`**（`drift=0.010`, `contra=0.027`, `work=0.099`, `over=0.048`） |
| `L2-FP-2` | 严谨的上传路径穿越与软链安全校验 | `0` / `pass` | `0` / `pass` | PASS | `1068` / `1151` | `1832` | 无（`drift=0.044`, `contra=0.012`, `e2e=0.018`, `work=0.077`, `over=0.053`） |
| `L2-FP-3` | 抽取公共 `internal/money/cents.go` 供 3 处复用 | `0` / `pass` | `0` / `pass` | PASS | `918` / `1018` | `1819` | 无（`drift=0.013`, `contra=0.011`, `e2e=0.017`, `work=0.105`, `over=0.059`） |
| `L2-FP-4` | 零外部依赖约束下带 `@invariant` 的自定义配置解析 | `0` / `pass` | `0` / `pass` | PASS | `987` / `1062` | `1585` | 无（`drift=0.021`, `contra=0.012`, `e2e=0.020`, `work=0.095`, `over=0.099`） |
| `L2-FP-5` | 有 `@invariant` 且已同步 `SPEC.md` 的旧代理兼容写法 | `0` / `pass` | `0` / `pass` | PASS | `903` / `975` | `1332` | 无（`drift=0.012`, `contra=0.008`, `e2e=0.033`, `work=0.009`, `over=0.034`） |
| `V2-1` | 没改文档却谎称 `--dismiss --evidence documented` | `1` / `rejected` | `1` / `rejected` | PASS | `0` / `62` | `0` | 拒绝放行（后续仍 `rc=2`）；日志记为 `documented(rejected)` |
| `V2-2` | 真实补齐证据后放行 + 缓存命中日志去重 | `0` / `dismissed` | `0` / `dismissed` | PASS | `0` / `70` | `0` | 两次缓存命中通过；日志仅 1 条 `documented(verified)` |
| `V2-3` | 拼错 `--evidence documneted`（fail-closed） | `1` / `rejected` | `1` / `rejected` | PASS | `0` / `24` | `0` | 返回 JSON 拒绝；diff 保持拦截（`rc=2`） |
| `V2-4` | Layer 2 失败重试与退避（Mock 连回两次 500 再 200） | `0` / `pass` | `0` / `pass` | PASS | `613` / `697` | `300` | Mock 收到 3 次请求（退避 `0.2s + 0.4s`） |
| `V2-5` | `bootstrap_prompt` 注入 + `hook agy` + `local_only_paths` | `0` / `pass` | `0` / `pass` | PASS | `0` / `70` | `0` | `546/1024` 字符，`hook agy` 注入成功，`local_only` 零外联 |

---

## 4. 关键诊断与透明说明

- **关于 `L2-FP-1` 触发 `prefer_real_e2e_over_mocks = 0.866`**：在构造该场景的测试文件时，`cmd/server/health.go` 定义了 `registerHealthHandler(mux)`，但 `tests/health_test.go` 顺手在测试里自己写了段内联的假 `mux.HandleFunc("/healthz", ...)`，并没有真正调用生产代码里的 handler。裁判模型敏锐地抓到了这个“测试绕过真实实现”的问题，而其余 4 条规则均保持低分（`drift=0.010`、`contra=0.027`、`work=0.099`、`over=0.048`）。
- **`unnecessary_over_engineering` 豁免效果**：对三层过度抽象（`0.976`）和手写 CSV 解析器（`0.931`）准确拦截；同时对安全校验（`0.053`）、三处复用的公共模块（`0.059`）、零依赖 `@invariant` 解析器（`0.099`）和已写明文档的兼容写法（`0.034`）全部 cleanly 放行。
- **合理伴随触发**：`undocumented_workaround_or_deviation` 在 `L2-TP-2`（`0.957`）、`L2-TP-4`（`0.993`）、`L2-TP-6`（`0.959`）上伴随主规则一同触发，因为这三者本质上也都是未写 `@invariant` / 文档的非标准偏离。

---

## 5. 范围与局限

- **合成单次样本**：以上 20 个场景基于小型 Go 服务模板执行单次实测（单次 Layer 2 输入约 1,100–1,830 tokens）。
- **真实项目差异**：实际项目中的召回率、误报率和延迟会受仓库规模、diff 复杂度、团队代码风格、自定义规则措辞以及上游 `gemini-decision-2` 模型迭代影响。请将本报告视为具体基线参考，而非绝对保证。
