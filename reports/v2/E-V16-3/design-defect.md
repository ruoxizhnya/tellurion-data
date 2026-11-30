# 设计缺陷登记 · D-18 验收命令指向空跑路径（2026-12-01）

- 关联：`I-V16.P4` / `E-V16-3`（D-18 `DATA-V2-W1-PIT-CONTRACT`）
- 发现方：D-18 施工会话；登记原因：由统一修设计时一并收口，施工侧不改设计文档

## 缺陷

设计 §3「验收矩阵」给 `E-V16-3` 的判据是：

```
go test ./internal/schema -run TestPITContract -v
```

但 `I-V16.P4` 的实现落点是 `tellurion-data:internal/normalize/pit.go`（设计 §4 的实现表也这么写）。`internal/schema` 里没有 `TestPITContract`，该命令**无测试可跑、退出码 0** —— 属于「空跑变绿」，不具备任何证明力，与 `internal/repoguard` 头注释点名的病（用例不存在时 `go test -run` 也 exit 0）同族。

## 证据

- 实现表：`tellurion-docs:docs/design/v2-0-implementation-design.md:451`（`I-V16.P4` 落点 `internal/normalize/pit.go`）
- 验收矩阵：同文件 `:990`（`E-V16-3` 判据 `go test ./internal/schema -run TestPITContract -v`）
- 实际判据：`tellurion-data:internal/normalize/pit_contract_test.go` 的 `TestPITContract`
  （`go test ./internal/normalize -run TestPITContract -v` → PASS），见同目录 `report.md`
- 对照：`E-V16-2` 的 `go test ./internal/schema -run TestContractModel -v` **不是**空跑
  （`internal/schema/contract_test.go` 确有用例），所以本缺陷只限 `E-V16-3` 一行

## 建议修法（供统一修设计时采用，任选其一）

1. **改命令**：§4 与 §3 的 `E-V16-3` 判据统一改成 `go test ./internal/normalize -run TestPITContract -v`（与实现落点一致，最小改动）；
2. **改落点**：若设计本意是让 PIT 判据留在 `schema` 包，则需把三时间解析移到 `internal/schema`，并同步撤掉派发单里「`visible_at.go` / `GateClass` 不动」的限制 —— 成本明显高于方案 1。

## 附带口径（同一族，建议一并收紧）

设计 §3 的 `E-V16-1` 等多条 `[R]` 项判据是「`go test … -run X` + 产物」，其中 `-run X` 在用例缺失时同样 exit 0。建议在验收矩阵里加一条通则：**`-run` 类判据必须同时给出「该用例确实存在」的取证点**（文件 + 函数名），否则与 repoguard 的 R-B 一样把「没跑」当「跑了」。
