# D-20 · 隔夜指标源登记（`DATA-V2-W1-OVERNIGHT-SOURCE` / `I-V32.P1`）

- 会话/任务：D-20 `DATA-V2-W1-OVERNIGHT-SOURCE`（`I-V32.P1`）
- 登记日：2026-12-01
- 交付物：`internal/schema/market.go` 的 `market.overnight_indicators`；`internal/ingest/overnight.go`
  的四指标登记与盘前三态判定；三个源声明扩可选 `indicator_code`；`reports/v2/E-V32-2/report.md`

## [T] 存量证据目录

- `E-V32-2` — D-20 隔夜指标源：`report.md` 记六条判据（四指标齐备 / 海外盘前「未覆盖」且非 true-false /
  源缺失「不可用」/ 境内对照「可见」/ 未知编码拒收 / 三源声明 `indicator_code`），`mutation.log` 记
  「未覆盖 → 可见」注入的退出码（1）与还原前后 SHA256（逐字节一致）。产物是单测本身
  （`TestOvernightSource`），故走 `[T]`。
