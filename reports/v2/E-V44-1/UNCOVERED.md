# E-V44-1 · 未覆盖声明

- 任务：D-21 `DATA-V2-W1-V1-LAKE-EVIDENCE`（`I-V44.P1`）与 D-22 `DATA-V2-W1-V1-WIDE-EVIDENCE`（`I-V44.P2`）
- 应产出的证据：`reports/v2/E-V44-1/{lake-roundtrip.md,identity.md,matrix-summary.md}`（D-22 另有
  `wide-table.md` / `explain.txt` / `row-sample.csv` / `two-state-hash.csv`）

## 原因

W1 尚未施工 D-21/D-22：这两条是「用真实数据证明 V1 结论仍成立」，前置是 D-01（湖）、
D-03（数据集身份）、D-09（目录矩阵）与 W1-02（钉版本 TimescaleDB 容器）；目前四者都未就绪，
任何证据都只能是抄设计稿的假数据。本条声明未覆盖。

## 重开条件

1. D-01、D-03、D-09 落地，且 W1-02 容器 healthy（D-22 的宽表腿只能在它上面取）；
2. D-21/D-22 按六字段任务单落地，按 ADR-047 D6 六项证据格式产出上述文件；
3. 破坏验证（湖回读少一列 / 宽表 `EXPLAIN` 失去 chunk exclusion 必须红）记录进
   `mutation.log`，随后删除本文件。
