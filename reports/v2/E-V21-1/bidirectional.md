# E-V21-1 · 双向导出 hash（身份侧）与反向拒绝

- 任务：`E-V21-1` 的 `I-V21.P2` 腿，随 D-06（`I-V21.P3`）落地；`I-V21.P1` 腿见同目录 [`report.md`](report.md)
- 代码：`internal/serving/promotion_test.go`（`TestBidirectionalExportIdentity`）＋ `dataset.go` 的转正方向守卫
- 本文件的 Parquet 导出与 lake 导入路径**不属本条**：那是 D-04（`I-V04.P5`），见 §4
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
| Parquet 双向导出（`normalizeExportFormat` 接受 parquet、`export_id` 按格式区分、导入路径） | 未做 | D-04（`I-V04.P5` / `I-V21.P2`）：落地后把 `roundtrip.csv` 放 `E-V04-1/`，并把本条 §1 的「身份对拍」扩到 Parquet 包 |
| lake → serving 的导入实现 | 未做 | 同上，D-04 |
| 真 PG 宽表腿 | 未跑 | D-22 / W1-02 |
