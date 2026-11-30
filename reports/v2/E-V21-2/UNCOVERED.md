# E-V21-2 · 覆盖状态说明（历史声明）

- 任务：D-07 `DATA-V2-W1-CONSISTENCY-AUDIT`（`I-V21.P4`）
- 当前状态：**已覆盖**。真实证据见同目录 [`consistency.md`](consistency.md) 与 `mutation.log`。

## 原因（原未覆盖声明）

W1 施工前 D-07 未落地：一致性审计依赖湖/宽表两侧的可抽检数据与 D-01/D-03 的口径。
该前置已满足（D-01 湖夹具与部署库同窗口真实数据，22,234 个键、抽 1,112 个、`mismatch=0`），
`internal/evidence/consistency.go` 与 `TestConsistencyAudit` 已交付，故本条不再是未覆盖。

## 重开条件

若 `reports/v2/E-V21-2/consistency.md` 与 `mutation.log` 被删除或失效，或
`go test ./internal/evidence -run TestConsistencyAudit -v` 不再覆盖「不一致即阻断」，
则本条回到未覆盖状态，需按 D-07 六字段任务单重做。
