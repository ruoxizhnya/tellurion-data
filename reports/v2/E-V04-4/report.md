# E-V04-4 · 数据集统一身份与两态同 hash（D-03 交付）

- 任务：`DATA-V2-W1-DATASET-IDENTITY`（`I-V04.P4`）＋ 同单覆盖 `I-V21.P1`
- 派单：`tellurion:reports/v2-0-w1-dispatch-prep-2026-12-01.md` §7 D-03（F-3 同文件合并）
- 代码：`internal/serving/version.go`（身份类型与派生）、`internal/serving/dataset.go`（`ResolveResult.Identity`）、`internal/serving/dataset_identity_test.go`
- 前置：D-01 `internal/lake`（提交 `1700dd0`，`lake.Manifest.ContentHash` 是唯一内容口径）
- 边界：`export.go` 未动（归 D-04）、`go.mod` / `go.sum` 未动；`internal/lake/*` 只调用不改
- 登记：`reports/v2/COVERAGE.d/d-03-dataset-identity.md`（`[T]`）

## 1. 口径（写清楚，便于 D-06 / D-07 / D-08 接手）

1. **身份不是第二套 hash 口径**：`DatasetIdentity.Hash` 只由 `Metadata.snapshotInput(calendar).Hash()`
   产出（`contracts.DatasetSnapshotInput` 是唯一定义处），六分量与 ADR-047 D2 冻结口径一致，不升分量。
2. **`as_of` 不是身份**：`DatasetIdentity` 的完备性检查刻意不看 `AsOf`，同六分量、不同 `as_of` 同 hash
   （`DATA-V2-SNAPSHOT-ASOF-NOT-IDENTITY`）。
3. **身份缺失禁止转正**：六分量缺任一（尤其未登记的 `data_version`）⇒ `ErrIdentityMissing`，
   不返回零值 hash 顶替。resolve 仍按既有裁决回 200（`DATA-V2-RESOLVE-AUTH`），但**不携带** `identity`。
4. **两态同 hash 以湖侧可比为前提**：可比的内容地址只来自 D-01 的 `lake.Manifest.ContentHash`；
   `WithLakeContent` 先用 `lake.Manifest.Validate()` 与「行数 / 分区窗口」判可比，不可比即拒绝；
   `SameSnapshotAs` 要求两侧都有湖侧内容地址，否则报 `ErrIdentityIncomparable`——**不可比不是一致**。
   `Dataset.Digest`（`encodeBars` 口径）**不参与**两态比对，它不是湖侧口径。

## 2. 两态 hash 对照表（真实取值，2026-12-01）

同一批内容（2 标的 × 2 交易日 = 4 行）分别在两处独立物化（`lake.NewWriter` 写两处根目录，
第二态再经 `lake.ReadHeap` 读回复算），身份由同一 `Metadata` 派生：

| 项 | 取值 | 说明 |
|---|---|---|
| `dataset_snapshot_hash`（两态相同） | `82c9ebecbf9040a5efec8bac0b78e87c2dc36119ed0cb068b3be20b8418f32a8` | 六分量，contracts 唯一定义 |
| 湖侧内容地址 · 态 A（研发湖） | `a07015fa861b149bf147efded67957a81b6edf869ac1e5340ca9ba2bac4315b0` | `lake.NewWriter` 直写 |
| 湖侧内容地址 · 态 B（独立物化 + 读面复算） | `a07015fa861b149bf147efded67957a81b6edf869ac1e5340ca9ba2bac4315b0` | 与态 A **逐字节同值** |
| 湖侧内容地址 · 人为改一行（volume +1） | `6864c3dc0e09e56064746930c98f1dcbbea0bf6e3af72388c9e0804bd4574cda` | 不一致被 `SameSnapshotAs` 判 `ErrIdentityMismatch` |

```text
go test ./internal/serving -run TestDatasetIdentityTwoStates -v -count=1
--- PASS: TestDatasetIdentityTwoStates (0.01s)
    dataset_identity_test.go:249: E-V04-4 两态：identity=82c9ebecbf9040a5efec8bac0b78e87c2dc36119ed0cb068b3be20b8418f32a8 lake_content_a=a07015fa861b149bf147efded67957a81b6edf869ac1e5340ca9ba2bac4315b0 lake_content_b=a07015fa861b149bf147efded67957a81b6edf869ac1e5340ca9ba2bac4315b0 rows=4
    dataset_identity_test.go:265: E-V04-4 改一行后：lake_content_c=6864c3dc0e09e56064746930c98f1dcbbea0bf6e3af72388c9e0804bd4574cda（与 a/b 不等）
```

## 3. 判据实跑

```text
go test ./internal/serving -run TestDatasetIdentity -v -count=1
--- PASS: TestDatasetIdentity (0.00s)
    --- PASS: .../同一_metadata_两次派生同_hash
    --- PASS: .../改_adjustment_basis_→_hash_变
    --- PASS: .../改_data_version_→_hash_变
    --- PASS: .../calendar_hash_变了_hash_必须变
    --- PASS: .../改_as_of_→_hash_不变
    --- PASS: .../缺_data_version_→_显式错误而非空_hash
    --- PASS: .../identityOrAbsent_只吞身份缺失
--- PASS: TestDatasetIdentityTwoStates (0.01s)
ok  	tellurion-data/internal/serving	0.073s
```

- 「改 `calendar_hash`」用**真的换一份交易日轴**（并同步回显）来验：只改回显字段会被
  `validateEcho` 拦成 `ErrSnapshotMismatch`，那证明的是回显防漂移，不是 hash 敏感。
- `identityOrAbsent` 只吞 `ErrIdentityMissing`；回显漂移（`ErrSnapshotMismatch`）照常上抛。

## 4. 破坏验证

见同目录 `mutation.log`：两轮（hash 派生忽略日历 / 内容地址比较方向反转），四要素齐全，
逐字节还原后两份 SHA256 相同（`847F0159…675B0A`）。

## 5. 未覆盖（不得写成通过）

| 项 | 状态 | 归属 / 重开条件 |
|---|---|---|
| **真 TimescaleDB 宽表腿的两态同 hash** | 未跑：本单两态都在湖侧（两处独立物化 + 读面复算），宽表腿要 W1-02 容器与真实 `market.*` 行 | D-22（`I-V44.P2`）在 W1-02 容器上取 `two-state-hash.csv`；本条只承诺「湖侧可比 + 六分量同源」 |
| `identity` 落进 `Dataset` / 缓存条目 | 未做：`Cache` 持有 `calendar`，是 D-08 的扩展点（本单只在 `ResolveResult` 上携带） | D-08 施工时把 `DatasetIdentity` 下沉进 `cacheEntry`，并重跑 `./internal/serving` 包级全测 |
| 转正记录（源 hash + 目标分区） | 未做 | D-06（`I-V21.P3`） |

## 6. 门禁

`go build ./...` = 0、`go vet ./...` = 0、`go test ./... -count=1` = 0（17 包全 ok）；
`internal/serving` 包覆盖率 **93.8%**（仓门 54%）。
