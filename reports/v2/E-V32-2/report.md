# E-V32-2 · 隔夜指标源与盘前可见性（D-20 `DATA-V2-W1-OVERNIGHT-SOURCE` / `I-V32.P1`）

- 施工日：2026-12-01
- 判据命令：`go test ./internal/ingest -run TestOvernightSource -v -count=1`
- 口径依据：ADR-049 D5（海外指标 `ingest_time` **不得**当盘前可见）

## 判据与结果

| 判据（派单 D-20 验收） | 落点 | 结果 |
|---|---|---|
| 四指标齐备（USD/CNH、US10Y、A50、VIX） | `OvernightIndicators()` 四条登记，码集与 `market.overnight_indicators.indicator_code` 的 CHECK 词表逐字一致 | PASS（子用例 `four_indicators_are_registered…`：条数、码集、名称、单位、源均校验） |
| 海外指标盘前判定返回「未覆盖」而非 true/false | `PremarketVisibility(ind, true)` 对四个海外指标全部返回 `未覆盖`，并显式断言不等于 `"true"`/`"false"` | PASS（子用例 `overseas_indicators_are_not_covered…`） |
| 源缺失返回「不可用」 | `PremarketVisibility(ind, false)` 全部返回 `不可用` | PASS（子用例 `missing_source_is_unavailable…`） |
| 三态第三支（境内日历指标可见） | 构造 `Overseas:false` 的指标 → `可见` | PASS（子用例 `domestic_calendar_indicator_stays_visible`） |
| 未知编码不被静默放过 | `LookupOvernightIndicator("nasdaq")` 返回 `ErrUnsupported`；空码返回 `ErrDeclarationInvalid` | PASS（子用例 `unknown_indicator_is_rejected…`） |
| 三个源声明接收 `indicator_code` | `tushare_macro` / `yahoo_finance` / `alpha_vantage` 的 wire schema 各有可选 `indicator_code`（string，非必填） | PASS（子用例 `three_overnight_sources_declare…`） |

## 边界（本轮显式不做）

- **不做阈值判定**：隔夜指标的阈值与保守默认归 risk（`I-V32.P2`），本仓只登记指标与可见性口径。
- **不改既有 macro 字段语义**：`indicator_code` 是纯加法字段，`indicator`/`obs_date`/`value`/`unit`/`source`/`as_of` 六字段的名字、类型、必填性一个没动。
- **表本轮零写者**：`market.overnight_indicators` 在 `docs/db-schema.md` §9.2 登记为 ⏸，取数/写面另单。
