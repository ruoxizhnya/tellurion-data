# E-V16-1 · 数据宽度矩阵（D-15 `DATA-V2-W1-WIDTH-BACKFILL` / `I-V16.P2`）

- 施工日：2026-12-01
- 判据命令：`go test ./internal/schema -run TestWidthMatrix -v -count=1`
- 矩阵产物：`reports/v2/E-V16-1/width-matrix.csv`（资产 × 字段 × 是否接入 × 落点 × 来源）
- 与本条的另半边：SLO 侧（覆盖率/延迟）由 D-13 交付，登记在 `reports/v2/E-V05-1/`；
  本文件只负责**宽度侧**，两者合起来才是 E-V16-1 的完整验收对象。

## 「是否接入」的判定口径

| 取值 | 判据 | 反面 |
|---|---|---|
| `已接入` | 本仓 `Statements()` 里有该列的真实 DDL **且** 来源端点明确（矩阵 `来源` 列） | 只在文档里写过字段名 |
| `未接入` | 上游端点有该字段，但本仓**故意不建列**（本轮不做）；落点写 `-` | 建了空列却不标缺失，等于用空表冒充已接入 |

矩阵不写第三种取值：`部分接入` 会让「缺什么」变成一句含混话；取数与落库分离的事实写在
`来源` 列（同一端点）与表注释里，不在状态列上打折扣。

## 覆盖面

| 资产 | 已接入（本仓表列） | 未接入（上游有、本轮不建） | 落点表 | 上游端点 |
|---|---|---|---|---|
| 两融 | `rzye` / `rzmre` / `rzche` / `rqye` / `rqyl` / `rqmcl` / `rqchl` / `rzrqye` | `rz_net` / `rq_net`（上游派生，可由已接入列算） | `market.margin_trading` | `tushare:margin_detail` |
| 解禁 | `ann_date` / `float_date` / `float_share` / `float_ratio` / `holder_name` / `share_type` | `unlock_batch` | `market.share_unlock` | `tushare:share_float` |
| 质押 | `ann_date` / `holder_name` / `pledge_share` / `pledge_ratio` | `pledge_count` / `pledgor_type` | `market.share_pledge` | `tushare:pledge_stat` |
| ETF 份额 | `trade_date` / `total_share` / `unit` | `nav` / `close_price` | `market.etf_shares` | `tushare:fund_share` |
| 日频估值（股本三列） | `total_share` / `float_share` / `free_share` | — | `market.daily_basic`（幂等 `ADD COLUMN`） | `tushare:daily_basic` |

## 判据与结果

| 判据（派单 D-15 验收） | 落点 | 结果 |
|---|---|---|
| 四类字段各有登记行 | `TestWidthMatrix` 的 `widthAssets` 覆盖两融/解禁/质押/ETF份额 | PASS |
| 缺字段行值为「未接入」 | 每类资产必须同时有 `已接入` 与 `未接入` 行，`未接入` 行落点写 `-` | PASS |
| CSV 无空单元格 | 逐行逐列非空；表头固定五列 | PASS |
| 「已接入」不是空话 | 每行落点按 `market.<table>.<column>` 解析，必须在该表 `Statements()` 文本里命中（标识符边界匹配） | PASS |
| 声明扩字段是纯加法 | `TestDeclarationFields`：旧五字段名字/类型/单位/必填性逐字不变，股本三列非必填、单位 `share` | PASS |
| 扩字段不打翻注册门 | `TestDeclarationFields` 子用例：12 个内置 connector 仍全部通过 `Registry.Register` | PASS |

## 破坏验证

`mutation.log` 记两条真实改坏：① 矩阵落点指向不存在的列 → `TestWidthMatrix` FAIL（exit 1）；
② 从 DDL 删 `total_share` 加列 → 同用例 FAIL（exit 1）。两条都在还原后按 SHA256 核对
**逐字节一致**并复跑 exit 0。

## 边界（本轮显式不做）

- 四条新表**没有写者与取数腿**（`docs/db-schema.md` §9.2 登记为 ⏸ 零写者，重开条件写在表内）；
  矩阵的 `来源` 列只声明端点，不声称已跑通取数。
- 不新增 `data_type`：契约 `dataprotocol` 仍是 15 个，宽度补项落在既有类型（`daily_basic`）与
  新表列上，不引入仓外新类型。
