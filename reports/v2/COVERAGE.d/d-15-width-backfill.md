# D-15 · 数据宽度补项登记（`DATA-V2-W1-WIDTH-BACKFILL` / `I-V16.P2`）

- 会话/任务：D-15 `DATA-V2-W1-WIDTH-BACKFILL`（`I-V16.P2`）
- 登记日：2026-12-01
- 交付物：`internal/schema/market.go` 四张宽度表 + `market.daily_basic` 三条幂等加列；
  `internal/ingest` 声明扩字段（纯加法）；`reports/v2/E-V16-1/{width-matrix.csv,width-matrix.md}`；
  `reports/v2/E-V16-1/mutation.log`

## [R]/[Q] 登记项

- `E-V16-1` — D-15 数据宽度矩阵（`width-matrix.csv` 逐行对账 + `width-matrix.md` 口径）：
  `TestWidthMatrix` 断言四类资产各有登记行、「未接入」显式标缺失、无空单元格，并把每条
  「已接入」的落点钉在 `Statements()` 的真实列上；`mutation.log` 记两条真实改坏的退出码与
  还原前后 SHA256（逐字节一致）。SLO 半边由 D-13 交付（`reports/v2/E-V05-x/` 下的
  质量门目录），本登记只承接宽度半边。

## 说明：从 `w1-00-evidence-gate.md` 移除的占位行

`w1-00-evidence-gate.md` 原先有一行占位（「数据宽度矩阵…当前未覆盖」）。按「谁交付谁登记」，
本文件登记后已把该占位行删除（否则 R-F 会报同一编号出现在两个文件里）。
