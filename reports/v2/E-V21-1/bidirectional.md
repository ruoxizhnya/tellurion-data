# E-V21-1 · 双向导出 hash（身份侧）与反向拒绝

- 任务：`E-V21-1` 的 `I-V21.P2` 腿，随 D-06（`I-V21.P3`）落地；`I-V21.P1` 腿见同目录 [`report.md`](report.md)
- 代码：`internal/serving/promotion_test.go`（`TestBidirectionalExportIdentity`）＋ `dataset.go` 的转正方向守卫
- 本文件的 §1 是身份侧（JSON 包）；Parquet 导出与 lake 导入路径是 D-04（`I-V04.P5`），见 §5
- 登记：仍是 `reports/v2/COVERAGE.d/d-03-dataset-identity.md` 的 `E-V21-1`（不新建登记文件，避免 R-F 跨文件重复）

## 1. 三条判据与实跑

```text
go test ./internal/serving -run TestBidirectionalExportIdentity -v -count=1
    promotion_test.go:302: E-V21-1 双向：export_id=03152a41a22bf842
      dataset_hash=82c9ebecbf9040a5efec8bac0b78e87c2dc36119ed0cb068b3be20b8418f32a8
      反向=serving: promotion direction is not allowed 不一致=failed
--- PASS: TestBidirectionalExportIdentity (0.00s)
```

| 判据 | 断言 |
|---|---|
| 导出→导入 hash 相同 | 用 D-04 的 `BuildExport`（**只调用，不改**）从 `Dataset` 构包：`package.dataset_hash` = 统一身份 `Hash`；再用包内 `metadata` 重建身份，`Hash` 逐字节相同；同请求二次导出 `export_id` 与 `Digest` 不变（幂等） |
| 生产→研发方向拒绝 | `Promote(direction=production_to_research)` ⇒ `ErrPromotionDirection`，目标端零写、零回滚、零账目 |
| hash 不一致阻断 | 目标读回 ≠ 源湖侧内容地址 ⇒ `ErrIdentityMismatch` + 账目 `failed`，目标分区被回滚清空（不产出） |

`dataset_hash=82c9ebec…f32a8` 与 D-03 两态对照表里同一个值——导出身份、转正源身份、
湖内容地址三者因此可对拍，而不是各算一套。

## 2. 破坏验证

见 `mutation.log` 第 2 轮：把方向守卫 `!=` 改成 `==`（放行生产反写研发），
`TestBidirectionalExportIdentity` 变红（`Expected error ... but got nil`），
逐字节还原（SHA256 `747138A5…56D8F7` 前后一致）后复绿。

## 3. 边界说明

- `export.go` **未改**：本条只读它的公开面（`BuildExport` / `ExportPackage` / `exportFormatJSON`）。
- 反向拒绝的执法点在 `dataset.go` 的 `Promote`（D-06），不是导出层——所以「导出」与「转正」
  两个入口共享同一方向口径，不会出现「导出层拒了、转正层放行」。

## 4. 未覆盖（不得写成通过）

| 项 | 状态 | 归属 / 重开条件 |
|---|---|---|
| Parquet 双向导出（`normalizeExportFormat` 接受 parquet、`export_id` 按格式区分、导入路径） | 已落（2026-12-01，D-04） | 见 §5；`roundtrip.csv` 放 `E-V04-1/` |
| lake → serving 的导入实现 | 已落（2026-12-01，D-04） | 见 §5（`ImportParquet`） |
| 真 PG 宽表腿 | 未跑 | D-22 / W1-02 |

## 5. Parquet 腿（D-04 补充，`I-V04.P5` + `I-V21.P2`）

- 代码：`internal/serving/export.go`（`exportFormatParquet` / `writeParquetExport` /
  `ImportParquet` / `ExportDirection`）；用例 `internal/serving/export_parquet_test.go`
- 同目录产物：`E-V04-1/roundtrip.csv`（导出/导入 hash 两列对照）；破坏验证见
  `E-V04-1/mutation.log` 第 3 段

```text
go test ./internal/serving -run 'TestExportParquet|TestBidirectionalExport' -v -count=1
  export_parquet_test.go:143: E-V04-1 Parquet 导出：export_id=8dc45eaa08ee5eb2
    partition=market.ohlcv_daily_qfq/2026-10-22..2026-10-23 rows=4 bytes=2538
    lake_content=a07015fa…15b0 digest=f675fa2d…35da79
  export_parquet_test.go:152: E-V04-1 存储坐标：json=0fdb46972911350b parquet=8dc45eaa08ee5eb2（同一 dataset_hash）
  export_parquet_test.go:238: E-V21-1 Parquet 双向：export_id=8dc45eaa08ee5eb2
    dataset_hash=0e4f4ecd…b880df3 lake_content=a07015fa…15b0 digest=f675fa2d…35da79
--- PASS: TestExportParquet (0.03s)
--- PASS: TestBidirectionalExport (0.01s)
```

| 判据 | 断言 |
|---|---|
| 导出 / 导入同 hash | `dataset_hash` 前后逐字节相同（`0e4f4ecd…b880df3`）；`content_digest` 前后相同（`f675fa2d…35da79`）；读回行逐字段等于源行（浮点按位比、`visible_at` 按瞬时比） |
| 格式进 `export_id` | 同一 `dataset_hash` 下 json=`0fdb46972911350b`、parquet=`8dc45eaa08ee5eb2`；二次 parquet 导出 id 与湖内容地址不变、湖根不新增文件 |
| 反向（研发→生产）拒绝且零写入 | `BuildExport(WithDirection(ExportResearchToProduction))` 与 `ImportParquet(Direction: research_to_production)` 均返回 `ErrExportDirection`（含「禁止反写」）；拒绝前后 lake 根**文件数与字节数都不变**（`dirState` 相等断言） |
| 两侧 hash 不一致阻断 | 期望身份不符 / 内容指纹不符 ⇒ `ErrIdentityMismatch`；湖侧 manifest 的 `content_hash` 被改 ⇒ `lake.ErrHashMismatch`；三者均不返回任何数据集 |

零残留：预检在临时目录里做（写→读回→比对），成功与失败两条路径都整目录删除，
用例断言临时父目录为空；真实湖根在预检失败时零产出（用例断言文件数 0）。

