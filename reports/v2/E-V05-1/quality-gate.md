# E-V05-1 · 统一质量门与 SLO（D-13 交付）

- 任务：`DATA-V2-W1-QUALITY-GATE`（`I-V05.P6` + `I-V16.P5`，W1 派单 F-5 合并）
- 代码：`internal/catalog/slo.go`（统一检查表 + SLO 定义与判定）、`internal/ingest/gate.go`（批次质量门，`GatePoints` 签名与行为不变）
- 门禁：
  - `go test ./internal/catalog -run TestSLOWidth -v` → 9 子用例全 PASS
  - `go test ./internal/ingest -run TestQualityGate -v` → 11 子用例全 PASS（七项各一条单项注入）
  - 仓库级 `go test ./internal/repoguard -run TestV2Evidence -v` → PASS（本文件即 R-B 要求的产物）

## 1. 为什么合并成一张表（F-5）

设计 `I-V05.P6` 要求把入库门扩成「缺失率/异常/时间戳单调/复权一致/跨源一致」五项，
`I-V16.P5` 要求把 SLO 扩成「覆盖率/延迟/缺失/异常」四项；两者都落
`internal/ingest/gate.go`、指标集合重叠（缺失率/异常）。若各写一套，就会出现两个
`Gate` 类型、两个「缺失率」阈值，谁先跑谁说了算。

本包因此只立**一张表**：`catalog.QualityChecklist()`（七项，五项质量 + 两项时效）。
入库门 `ingest.EvaluateQuality` 与 SLO 判定 `catalog.SLO.Evaluate` 都读它，
**没有第二个阈值来源**。

## 2. 七项统一检查表

| 检查项 | 阈值 | 方向 | 单位 | owner | 口径 |
|---|---|---|---|---|---|
| 缺失率 | 0.01 | ≤ | 比例 | 数据组（采集） | 必填字段为空（含 NULL）的点 / 总点数 |
| 异常 | 0.005 | ≤ | 比例 | 数据组（质量门） | 越界或自相矛盾的点 / 总点数（high<low、量为负、涨跌幅越界等） |
| 时间戳单调 | 0 | ≤ | 次 | 数据组（归一化） | 同标的下 TradeTime 倒退的次数（跨标的比较不算） |
| 复权一致 | 0 | ≤ | 次 | 数据组（复权账本） | 复权因子与 `market.adjust_baseline_changes` 对不上的条数 |
| 跨源一致 | 0 | ≤ | 次 | 数据组（双源裁决） | 同键异值且没有裁决留痕的条数（留痕格式见 `normalize.Reconcile`） |
| 覆盖率 | 0.95 | ≥ | 比例 | 数据组（采集） | 实际到位标的×交易日 / 应有标的×交易日 |
| 延迟 | 86400 | ≤ | 秒 | 数据组（调度） | 批次最晚 `VisibleAt` 到 `IngestTime` 的秒数 |

三条纪律：

1. **每项独立可失败**：`TestQualityGate` 的「七项单项注入即拒」逐项把值压到阈值外，
   每次只允许红一项，并断言拒绝原因含项名、实测值、阈值、owner、批次号；
2. **不做 fail-fast**：多项不合格一次全报（`QualityGateError.Failures` 按检查表顺序）；
3. **检查表加项而实测值没跟上即报错**：`EvaluateQuality` 取不到某项实测值时直接返回错误，
   不让新项「默认通过」；`quality_gate_test.go` 的「检查表与实测值映射不漂移」守这条。

拒绝原因样例（单测断言的真实文本形态）：

```
ingest: quality gate rejected the batch: 批次 "ohlcv_daily:tushare:2026-01-15" 有 1 项不合格 —— 覆盖率 实测 0.5 ≥ 阈值 0.95（数据组（采集））
```

## 3. 四类 SLO 与「未接入不等于达标」

`catalog.SLOItems()` = 覆盖率 / 延迟 / 缺失 / 异常，全部取自上面那张表，不另立口径。
按资产取目标（`catalog.AssetSLO(key)`），目标值走分层默认档：

| 分层 | 覆盖率 ≥ | 延迟 ≤ | 缺失率 ≤ | 异常率 ≤ |
|---|---|---|---|---|
| P0（价量/交易状态） | 0.99 | 18h | 0.001 | 0.0005 |
| P1（财务/估值） | 0.95 | 48h | 0.005 | 0.001 |
| P2（宏观/情绪） | 0.90 | 48h | 0.01 | 0.002 |
| P3（外盘/衍生品） | 0.90 | 24h | 0.01 | 0.002 |
| P4（另类） | 0.80 | 72h | 0.02 | 0.005 |

判定三态：`达标 / 未达 / 未接入`。**没有「默认达标」这一态**：
`Coverage = 未接入` 的资产（今天 10 项：两融、解禁质押、ETF 份额、宏观日历、
汇率、US10Y/A50/VIX、期权、可转债、国债期货、治理名单）即使观测到满值，
四类 SLO 也一律标 `未接入`，`SLO.Check` 返回 `ErrSLONotConnected` ——
没有数据时任何「覆盖率 100%」都只是没测，把它读成达标就是 SLO 造假。

达标判定含边界（等于阈值算达标），由「等于阈值算达标」子用例守。

## 4. 数值口径与待收敛项（不写成已校准）

- 七项阈值与分层目标都是**可评审的保守假设**，逐资产的真实目标待实测证据
  （本目录的 E-V44-1 湖/宽表证据、E-V16-1 宽度矩阵）落地后收敛；机制与数值解耦
  的理由与成本账本（`internal/catalog/cost.go`）一致；
- 本节**只判阈值，不算指标**：缺失率要按声明里的必填字段算、复权一致要读复权账本、
  跨源一致要看 `normalize.Reconcile` 的冲突留痕，这些在各条腿里做；
- E-V16-1 的**宽度半边（`width-matrix.csv`）不在本包范围**：它依赖 D-15
  （`DATA-V2-W1-WIDTH-BACKFILL`）补两融/解禁质押/ETF 份额/宏观日历四类字段。
  本包**不声称 E-V16-1 已翻绿**，该目录仍以 `UNCOVERED.md` 标注未覆盖，
  重开条件见该文件。

## 5. 覆盖与验证

| 项 | 结果 |
|---|---|
| `go test ./internal/catalog -run TestSLOWidth -v` | PASS（9 子用例） |
| `go test ./internal/ingest -run TestQualityGate -v` | PASS（11 子用例） |
| `go build ./... && go vet ./... && go test ./... -count=1` | 全 0 |
| `go test ./internal/repoguard -run TestV2Evidence -v` | PASS |
| 新增代码行覆盖 | `catalog/slo.go` 与 `ingest/gate.go` 新增函数 90.9%–100%（逐函数见 `mutation.log` 头） |
| 破坏验证 | 见 `mutation.log` mutation #8（阈值表改宽 / 未接入当达标，改坏即红、逐字节还原复绿） |

未覆盖（如实登记，不写成通过）：

1. **逐资产 SLO 实测值**未采集 —— 需要运行期观测（今日无真实批量入库证据）；
   本包交付的是「口径 + 判定机制 + 未接入不放行」，不是「24 项都已达标」；
2. `EvaluateQuality` 的「检查表与实测值漂移」错误分支在检查表未加项时不可达
   （由 `quality_gate_test.go` 的映射漂移用例在数据层等价守护），故未计入行覆盖。
