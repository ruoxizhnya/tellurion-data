# D-14 / D-18 · 合约模型与 PIT 三时间登记

- 会话/任务：D-14 `DATA-V2-W1-CONTRACT-MODEL`（`I-V16.P1`）＋ D-18 `DATA-V2-W1-PIT-CONTRACT`（`I-V16.P4`）
- 登记日：2026-12-01

## [T] 存量证据目录

- `E-V16-2` — D-14 四类型模型：`report.md` 记四条判据与 ADR-050 §5 R2/R3/R4 落地点，`mutation.log`
  记 `CanTransitionTo` 越级放行注入的退出码与还原前后 SHA256（`TestContractModel`）
- `E-V16-3` — D-18 PIT 三时间：`report.md` 记六条判据（最早可见时刻 / revised<announced / 非 UTC 留痕 /
  缺 effective_at 显式降级 / 未来与日历阻断）与两条口径判断，`mutation.log` 记「静默降级」注入的
  退出码与还原前后 SHA256（`TestPITContract`，在 `internal/normalize` 执行）；
  `design-defect.md` 记「设计 §3 给本项的判据命令指向 `internal/schema` 是空跑」这条待统一修设计的缺陷
