# E-V04-3 · 未覆盖声明

- 任务：D-02 `DATA-V2-W1-HYPERTABLE-BOOT`（`I-V04.P2`）
- 应产出的证据：`reports/v2/E-V04-3/explain.txt`（`pg_extension` / `hypertables` / `EXPLAIN` 含 chunk exclusion / 行数抽样）与 `report.md`

## 原因

W1 尚未施工 D-02，宽表 boot 的验证载体（W1-02 钉版本 TimescaleDB 容器）也还没起：
`E-V04-3` 的证据只能在 TimescaleDB 隔离栈里取，宿主原生 PG16 不提供 hypertable 与
chunk exclusion 行为，在本机跑出来的 `EXPLAIN` 不能作为该条证据。按「不得写假证据」的
口径，本条先声明未覆盖，不填占位内容。

## 重开条件

1. W1-02 `V2-W1-02-TIMESCALE-VERIFY` 落地：容器 healthy，端口/卷/网络与 `tellurion-next` 隔离；
2. D-02 按六字段任务单落地 `boot` 校验与失败语义；
3. 用该容器跑出真实 `explain.txt` 与 `report.md`，并把破坏验证（把 `verify.go` 的失败改为
   `Warn` 必须红）追加进 `mutation.log`，随后删除本文件。
