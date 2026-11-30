# E-V21-1 · 数据集身份输出（D-03 交付，`I-V21.P1`）

- 任务：D-03 `DATA-V2-W1-DATASET-IDENTITY`＝`I-V04.P4`（见 [`E-V04-4`](../E-V04-4/report.md)）＋本条 `I-V21.P1`
- 代码：`internal/serving/{version.go,dataset.go}`＋`internal/serving/dataset_identity_test.go`
- 判据来源：设计 §3 `E-V21-1`（`go test ./internal/serving -run TestIdentity -v`，失败模式「hash 不一致」）
- 登记：`reports/v2/COVERAGE.d/d-03-dataset-identity.md`

## 1. 输出形状

```go
type DatasetIdentity struct {
    Hash            string             // dataset_snapshot_hash（contracts 唯一定义）
    DataVersion     string             // = Components.DataVersion
    Components      IdentityComponents // 六分量（原始值 + universe/calendar 指纹）
    Sampling        IdentitySampling   // 采样口径：rows / symbols / content digest
    LakeContentHash string             // 湖侧（D-01）内容地址；空 = 未登记（两态不可比）
}
```

`/datasets/resolve` 响应新增 `identity`（`serving.ResolveResult.Identity`，`omitempty`），
既有键语义不变；未登记 `data_version` 时缺省。`docs/api-schema.md` §1 与 §3 已同步一句口径。

## 2. 判据实跑

```text
go test ./internal/serving -run TestIdentity -v -count=1
--- PASS: TestIdentity (0.00s)
    --- PASS: TestIdentity/六分量齐备：缺任一即构造失败 (0.00s)
        --- PASS: .../universe
        --- PASS: .../window_start
        --- PASS: .../window_end
        --- PASS: .../frequency
        --- PASS: .../data_version
        --- PASS: .../calendar_hash
        --- PASS: .../adjustment_basis
    --- PASS: TestIdentity/与_evidence.CanonicalHash_对同一_payload_取值一致 (0.00s)
    dataset_identity_test.go:207: E-V21-1 身份：hash=82c9ebecbf9040a5efec8bac0b78e87c2dc36119ed0cb068b3be20b8418f32a8 evidence=85e2b65ecc894ba567e89b253e3f7b69bf718d53f21b10d04ff07c0027b13d2b（改 adjustment_basis 后 54f566dcb9f2fa9e86346765e2603682d87b2838aa36c411fe41c634b75f9a40）
ok  	tellurion-data/internal/serving	0.065s
```

- **六分量齐备**：逐个抽掉 universe / window_start / window_end / frequency / data_version /
  calendar_hash / adjustment_basis，全部 `ErrIdentityMissing` 且 `Hash` 为空（不返回零值冒充身份）。
- **与 `evidence.CanonicalHash` 对同一 payload 取值一致**：`DatasetIdentity.IdentityPayload()`
  给出的载荷与「同一载荷换一种键序重建」经 `evidence.CanonicalHash` 得到同一个 64 位 hex；
  改任一分量后取值改变。
  两份 hash 的口径**不同且必须不同**：`Hash` 是 contracts 的域标签编码（`tellurion.dataset_snapshot_hash.v1`），
  `evidence.CanonicalHash` 是证据归档口径；这里只比对后者的一致性，不把两者混为一谈。

## 3. 破坏验证

见同目录 `mutation.log`：抽掉 `calendar_hash` 的完备性分支后
`TestIdentity/六分量齐备/calendar_hash` 变红（错成 `ErrSnapshotMismatch`），
逐字节还原后复绿（SHA256 `847F0159…675B0A` 前后一致）。

## 4. 未覆盖（不得写成通过）

| 项 | 状态 | 归属 / 重开条件 |
|---|---|---|
| `I-V21.P2` 双向导出 hash 一致（本条 E-V21-1 的另一半） | 未做：`export.go` 归 D-04，本单按派单明确不动它 | D-04 在 `export.go` 落地后，把 `bidirectional.md` 补进本目录，并复用本单的 `DatasetIdentity`（`SameSnapshotAs` 作为「导出→导入 hash 相同」的判据）与 `d-03-dataset-identity.md` 的登记（同一条 E-ID 只许一个登记文件，R-F） |
| 真 PG 宽表腿 | 未跑（同 E-V04-4 §5） | D-22 / W1-02 |
