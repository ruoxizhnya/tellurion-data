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

## D-16 追加：声明面腿（归属同上条存量证据，不另立编号）

- 2026-12-01 D-16 `DATA-V2-W1-NEW-ASSET-DECL`（`I-V16.P3`）交付四类新资产的**声明面**：
  `declarations_{options,convertible,futures,overseas}.go` + `builtinSpecs()` 四行登记 +
  缺合约主数据拒收（错误点名 `contract_id` / `symbol` / `currency`）。
- 判据：`go test ./internal/ingest -run TestOptionsDeclaration -v -count=1`（四声明可注册 /
  缺主数据报错含字段名 / 重复注册被拒 / Enabled=false 且 Fetch 显式拒收）。
- 破坏验证追加在 `reports/v2/E-V16-2/mutation.log` 的「附：D-16」一节；本编号仍由本文件
  独占登记，故 D-16 不新建 E-ID、也不在其它 COVERAGE.d 文件重复登记。

