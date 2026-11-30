# E-V16-2 · 合约/条款四类型模型（D-14 `DATA-V2-W1-CONTRACT-MODEL` / `I-V16.P1`）

- 施工日：2026-12-01
- 判据命令：`go test ./internal/schema -run TestContractModel -v -count=1`
- 形状依据：ADR-050（Status: Accepted，授权代裁）§D2 字段集 / §D3 冲突判定 / §D4 映射 / §5 R2-R4

## 判据与结果

| 判据（ADR-050 §3） | 落点 | 结果 |
|---|---|---|
| 四类型可构造且必填字段校验生效（缺必填即拒绝） | `contract_test.go` 子用例 `four_types_construct…` / `missing_required_field…` | PASS（每个类型各一例缺必填，错误点名字段；`errors.Is(ErrMissingRequiredField)`） |
| 同 ID 不同语义迁移返回错误（四条冲突各一例） | 子用例 `same_id_different_semantics…` | PASS（instrument `asset_class` / contract `multiplier` / term_structure `value`（身份含 `source`）/ clause_state 同时点不同 `state`，各返回 `ErrModelConflict`） |
| `MarketStatements()` 两次调用逐字节相同，且包含四类新表/新列 | 子用例 `market_statements_contain…` | PASS（`strings.Join(MarketStatements(), "\n")` 两次相等；含 3 张新表 + `market.stocks` 4 列） |
| 四类型 Go 字段与 ADR-050 §D2 逐字段对应 | `internal/schema/contract.go` | 逐条对表：`Instrument` 11 字段、`Contract` 12、`TermStructure` 7、`ClauseState` 7，与 §D2 表格一一对应（可空文本用零值、可空数值/日期用指针，落库 NULL） |

## 额外的 ADR 落地点（§5 裁决）

- R2 `contract_id` = `<exchange>:<symbol>`：`validContractID` 校验，`10006000` 这类无前缀 ID 被拒（子用例 `field_vocabularies…`）。
- R3 `tenor` 固定词表 + `expiry:<YYYY-MM-DD>`：`3m` / `expiry:2026-02-30` 被拒。
- R4 五态与迁移路径：`announced → pending|triggered → exercised|expired`，`triggered` 及之后缺 `evidence_ref` 拒收；`announced → exercised` 越级迁移在 `CheckMigration` 被拒。

## 说明：两处必要的外围改动

1. `internal/schema/market.go`：`MarketStatements()` 改为 `append([]string{…}, contractStatements()...)`，落实「走 MarketStatements() 聚合，不另立 DDL 入口」。
2. `internal/schema/schema_test.go` 的 `TestTableNames_MatchCreateStatements` 表数 25 → 28；`internal/schema/migration_sql_test.go` 由「脚本清单 == TableNames()」改为「脚本清单 ⊆ TableNames()」。后者理由：`migrations/0001_x1d_set_schema*` 是 X1d 那一次 public→market 搬迁的**冻结清单**，X1d 之后直接建在 `market` 的表若写进 `down.sql`，回滚会把它们搬去 `public`，属于有害改动。两个文件都只改这一处口径，未动 W0 的双时点语义与既有断言。
