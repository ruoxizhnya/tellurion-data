# D-01 / W1-03 · 研发湖 Parquet 往返与钉版登记

- 会话/任务：D-01 `DATA-V2-W1-LAKE-PARQUET`（`I-V04.P1`）＋ W1-03 列式依赖钉版
- 登记日：2026-12-01（从原共享 `COVERAGE.md` 迁出）

## [T] 存量证据目录

- `E-V04-1` — 研发湖 Parquet 往返 + mmap 零拷贝：`report.md` 记三条判据实跑与口径，`metrics.json`
  记真实行数/落湖字节/bench 数字，`bench-mmap.txt` 记 `internal/lake` 正式基准，`mutation.log`
  记两轮改坏应红与逐字节还原复绿，`vendor.md` 记列式依赖钉版与 ADR-051 一致性断言
