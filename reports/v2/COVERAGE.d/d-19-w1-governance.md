# D-19 · 治理事件源

- 会话/任务：D-19 `DATA-V2-W1-GOVERNANCE-SOURCE`（`I-V31.P1`）
- 登记日：2026-12-01

## [T] 登记项

- `E-V31-1` — 治理源单测：`go test ./internal/ingest -run TestGovernanceSource -v` 覆盖
  处罚/解禁解析落库、缺主数据/缺时间拒绝、源失败「不可用」标记；`mutation.log` 记
  「拿掉主数据拒绝分支 ⇒ 具名用例红、逐字节还原复绿」。
