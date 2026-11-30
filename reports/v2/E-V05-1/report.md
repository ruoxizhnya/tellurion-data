# E-V05-1 · 24 项数据目录矩阵（D-09 交付）

- 任务：`DATA-V2-W1-CATALOG-MATRIX`（`I-V05.P1`）
- 代码：`internal/catalog/{catalog.go,tier.go}`（tier 规则见 D-10）
- 产物：`reports/v2/E-V05-1/coverage-matrix.csv`（表头 + 24 行，逐行可 diff）
- 门禁：`go test ./internal/catalog -run TestCoverageMatrix -v`（单包）；
  仓库级 `go test ./internal/repoguard -run TestV2Evidence -v`（R-B 必须有产物 + 非空 `mutation.log`）

## 1. 矩阵的构造口径

设计 `I-V05.P1` 只规定「24 项 × 九列（维度/字段/频率/时点/存储/PIT/owner/成本/SLO）」，
**没有逐条枚举 24 项**。本表按「可取证」原则构造，不臆造：

- **已接入 14 项**：取现网真实存在的 wire 数据类型（`dataprotocol.DataType*`）与
  `market.*` 表，字段列逐列取自 `internal/schema/market.go` 与
  `internal/ingest/declarations_*.go` 的实测形状；
  存储列取 `internal/store/write.go` 的写面映射（含 B 集 → `market.market_activity`
  与 `quant.macro_series` 两条同步腿）。
- **未接入 10 项**：取设计文档点名的缺口，不新增需求——
  V-16.P2（两融、解禁/增减持/质押、ETF 份额、宏观日历）、
  V-16.P3（期权、可转债、国债期货）、V-31.P1（治理名单）、
  V-32.P1（USD/CNH 汇率、US10Y/A50/VIX）。这些项九列一律写「未接入」，
  缺口原因列写设计来源，计划批次列写对应任务单号（D-15 / D-16 / D-19 / D-20）。
- **六维归属**：股票自身与微结构 7 项、财务与基本面 5 项、国内宏观/产业链/情绪 5 项、
  外盘/汇率/亚太 3 项、衍生品/制度红利/内部镜像 3 项、审计与失效环境闭环 1 项，合计 24。

## 2. 准入判定（未登记数据拒绝进特征）

`catalog.EnsureRegistered(key)` 是特征层的入口判定：键不在目录里返回
`ErrUnregistered`，不给默认放行；`catalog.Lookup` 对未登记键返回 `ok=false`。
用例 `TestUnregisteredRejected` 覆盖「已登记放行 / 未登记拒绝 / 空键拒绝」。

## 3. 复现

矩阵由 `internal/catalog.DefaultRegistry().CSV()` 渲染，`TestCoverageMatrix` 会把它与
入库 CSV **逐字节比对**：改表不重生成即红。重生成方式（临时程序不留在仓内）：

```go
// 例：go run 一个调用 catalog.DefaultRegistry().CSV() 并写文件的小程序
```

## 4. 尚未覆盖的部分（不写「通过」）

- 24 项的运维侧取值（真实存储量、延迟实测、SLO 达标率）本表只登记**口径**，数值待
  D-01（`internal/lake`）与 D-21/D-22 证据落地后由 E-V44-1 补齐；
- 分层（P0~P4）与生产准入判定在 D-10 的 `tier.go` 落地，本报告不重复其验收；
- 未接入 10 项的接入证据不在本条范围，按各计划批次任务单验收。
