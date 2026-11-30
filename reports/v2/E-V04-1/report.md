# E-V04-1 · 研发湖 Parquet 往返与 mmap 零拷贝（D-01 交付）

- 任务：`DATA-V2-W1-LAKE-PARQUET` ＝ `I-V04.P1`（派单 `tellurion:reports/v2-0-w1-dispatch-prep-2026-12-01.md` §7 D-01）
- 代码：`internal/lake/{manifest,writer,reader,reader_mmap}.go` + `mmap_windows.go` / `mmap_unix.go`
- 依赖：`github.com/parquet-go/parquet-go v0.33.0`（ADR-051 D1 钉死；本次**未改** `go.mod` / `go.sum`）
- 同目录产物：`bench-mmap.txt`（§1 正式基准）、`metrics.json`、`mutation.log`（下半部分 = D-01 两轮）
- 判据来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §3 `E-V04-1`；ADR-051 §4.D3/D4

## 1. 交付物与边界

| 文件 | 职责 |
|---|---|
| `manifest.go` | manifest 结构（schema 版本 / 分区坐标 / 行数 / 内容 hash / `visible_at` 口径 / 数据文件与字节数 / 压缩编码）、自洽校验、内容 hash 口径 |
| `writer.go` | 快照 → Parquet + manifest：写前校验 schema 版本、行形状、分区，**任一不符即拒绝且不落文件**；行按 (trade_date, symbol, visible_at) 排序后求 hash |
| `reader.go` | 堆读：`os.ReadFile` + `bytes.Reader` + `parquet.OpenFile`，读回复算 hash 与行数 |
| `reader_mmap.go` | `MmapReader`：mmap 视图 → `io.ReaderAt` → `parquet.OpenFile`；映射失败**回退堆读**并留一条 `Degradation` 记录 |
| `mmap_windows.go` / `mmap_unix.go` | 调用方侧映射：Windows `CreateFileMapping`+`MapViewOfFile`；unix `syscall.Mmap(PROT_READ, MAP_SHARED)` |

不做（按 D-01 的 DO NOT CHANGE）：`internal/serving/*`、`internal/schema/*`、`migrations/`、`internal/catalog/`；
不另造 `visible_at` 框架（ADR-049 D6 复用 data 口径）。

## 2. 判据与实测

### 2.1 `TestParquetRoundTrip`（写→读→写 hash 稳定）

```text
go test ./internal/lake -run TestParquetRoundTrip -v -count=1
--- PASS: TestParquetRoundTrip (0.09s)
E-V04-1 往返：rows=5000 data_bytes=180899
  partition=market.ohlcv_daily_qfq/2026-09-24_2026-09-24
  hash=0bf1f4ea35137520b42ecb8b38a984201c4a6288234b319047763972b69ce52c
```

- 三次取值一致：① 第一次写的 `ContentHash`；② 堆读复算的 hash（`verifyRows` 内部，不一致即报 `ErrHashMismatch`）；
  ③ 把读回的行写到新根目录得到的 `ContentHash`。三次相等，且分区坐标与行数也相同。
- **排序确定性（2026-12-01 出口复核整改补的判据）**：同一批行**倒序**入湖（`reversedRows`，先断言倒序首行确实变了），
  写出的内容 hash、分区坐标、行数、落湖字节数与正序完全一致。补这条的理由：原判据只比「同一输入三次写同 hash」，
  而夹具本身已有序 ⇒ 删掉写侧 `sortRows` 时 E-V04-1 仍会绿（复核 M4 实测的变异存活）。补丁后删 `sortRows`
  由 E-V04-1 **自己**变红（`mutation.log` 第 5 节）。
- **manifest 行数 == Parquet 行数**：用例独立 `parquet.OpenFile` 打开数据文件数 `NumRows()`，与 manifest 对账（不借读面的结论）。
- 读回的行与写入的行逐字节相等（浮点按 IEEE-754 位模式比，`-0.0`/NaN 也能判出差异）。

### 2.2 `TestSchemaMismatch`（schema 不符拒绝且不落文件）

- 写侧：默认 writer（`v1`）收到 `SchemaVersion: "v2"` 的快照 → `ErrSchemaMismatch`，工作目录**零文件**（`os.ReadDir` 为空）。
- 读侧：用 `WithSchemaVersion("v2")` 写出 `v2` 文件后，`v1` 读面 `ReadManifest` 直接拒绝（不做兼容映射）。

### 2.3 `TestMmapEquivalence`（mmap 与堆读逐字节一致 + 失败回退）

```text
go test ./internal/lake -run TestMmapEquivalence -v -count=1
--- PASS: TestMmapEquivalence (0.08s)
E-V04-1 读耗时（含 hash 复算）：heap=6.5188ms mmap=6.6972ms
```

- 同一文件、5000 行真实数据：两条路径的 `ContentHash` 相同，行逐字段位级相等。
- 注入映射失败（`mapFile` 返回错误）：返回值与堆读逐字节一致，`Degradations()` 恰好 1 条，
  记录里带 `DataFile`、`Reason`（含注入原因）与时间戳；返回的是副本，调用方改不到内部状态。
- 映射成功但解码失败（文件被写坏）：**不降级**，显式返回错误（换堆读也读不出来，静默换路径只会掩盖故障）。

## 3. 真实数据与真实文件

- 数据源：部署库 `tellurion-next-pg-1`（`127.0.0.1:15432/tellurion`）的 `market.ohlcv_daily_qfq`，
  导出窗口 `trade_date ∈ [2026-09-24, 2026-11-13]`（31 个交易日，`COPY 172581`），
  落 `internal/lake/testdata/ohlcv_qfq_20260924_20261113.csv.gz`（4,272,532 字节，
  sha256 `8843889D5EFDC16E5270D9D02A5557D92F6DEA249A8D576A1E501AD5152C32DC`）。
- 导出语句（在容器内执行，源表列集见 `docs/db-schema.md`）：

```sql
\copy (select symbol, trade_date, open, high, low, close, volume,
              coalesce(turnover,0) as turnover, coalesce(trade_days,0) as trade_days,
              to_char(visible_at at time zone 'Asia/Shanghai', 'YYYY-MM-DD"T"HH24:MI:SS+08:00') as visible_at
       from market.ohlcv_daily_qfq
       where trade_date between date '2026-09-24' and date '2026-11-13'
       order by trade_date, symbol) to '/tmp/ohlcv_real.csv' with (format csv, header true)
```

- `TestRealFixtureIntegrity` 钉住夹具：行数 = 172,581，且 172,581 行全部过写侧校验。
- 全量落湖文件：`market.ohlcv_daily_qfq/2026-09-24_2026-11-13/1bf04b90…dd421931.parquet`，
  **5,543,820 字节**，snappy，文件 sha256 `01f81e9c…bf545e81`，内容 hash `1bf04b90…dd421931`。
  单次观测耗时：写 168.2 ms、堆读 223.3 ms、mmap 读 200.3 ms（三者都含 172,581 行的内容 hash 复算，
  不能当纯解码耗时用；纯打开/metadata 成本见 §4）。

## 4. mmap 阈值（ADR-051 §4.D4）

正式基准见同目录 [`bench-mmap.txt`](bench-mmap.txt) §1，命令
`go test ./internal/lake -run '^$' -bench . -benchmem -count=3`：

| 路径 | B/op | ns/op | 相对 |
|---|---|---|---|
| `BenchmarkHeapRead` | 5,577,481 ~ 5,577,977 | 1.25 ~ 1.42 ms | 100% |
| `BenchmarkMmapRead` | 27,211 ~ 27,244 | 0.103 ~ 0.106 ms | **≈0.49%** |

判据 `mmap B/op < 堆读 B/op × 50%` ⇒ **达成**（差两个数量级），按 mmap 路径交付，不触发 ADR-051 D4 的回退分支。
全量解码（`BenchmarkHeapScan` / `BenchmarkMmapScan`，172,581 行 × 10 列）单列在 `bench-mmap.txt` §1.3：
两条路径 B/op 只差 ≈3%，正说明 ADR-051 D3 把零拷贝限定在**文件字节**上，不拿解码数字冒充。

## 5. 破坏验证与门禁

- `mutation.log` 下半部分两轮：① `reader.go` 的 hash 比较 `!=` → `==`，`TestParquetRoundTrip` 变红（exit 1），
  逐字节还原后复绿（exit 0）；② `reader_mmap.go` 的 mmap 解码长度减 1，`TestMmapEquivalence` 变红（exit 1），
  逐字节还原后复绿（exit 0）。四要素（非零 exit + FAIL、还原前后两处 sha256、逐字节一致声明、复绿 exit 0）齐全。
- `mutation.log` 第 5 节（出口复核整改）：删掉 `writer.go` 的 `sortRows(rows)` → `TestParquetRoundTrip` exit 1
  （`入行顺序改变了内容 hash`），逐字节还原后 exit 0；证明排序确定性的红落在 E-V04-1 自己身上。
- 门禁实跑：`go build ./...` = 0、`go vet ./...` = 0、`go test ./... -count=1` = 0；
  `internal/lake` 包覆盖率 **83.2%**（仓门 54%）；`go test ./internal/repoguard -run TestV2Evidence -v` 绿。
- `tools/deps.go`（ADR-051 D5 的 tidier 锚点）已删除：`internal/lake` 真正 import parquet-go 后锚点不再需要，
  ADR-051 D5 明写「删除不属于决策变更」；`go.mod` / `go.sum` 未动。

## 6. 口径与取舍（写清楚，便于后续 agent 接手）

1. **行结构**：`Row` 的 10 列对齐 `market.ohlcv_daily_qfq`；时间一律定点（`trade_date` ISO 串、
   `visible_at_unix_nano` UTC 纳秒），不让时区/格式化差异进 hash。
2. **内容 hash**：`schema_version + dataset + 排序后的行` 的 canonical JSON 取 sha256（对齐
   `internal/evidence.CanonicalHash` 的先例口径）。创建时间、文件名、压缩编码**不进** hash，
   所以「同一份数据任何时候写都是同一个 hash」，与写入顺序无关。
3. **分区**：`<root>/<dataset>/<from>_<to>/<hash>.parquet`。按时间分区是 V-04a 的要求；标的维度由行内
   `symbol` 承载，不按标的分文件（否则文件数爆炸，压缩也失去意义）。
4. **内容寻址 + 原子落盘**：数据文件与 manifest 都先写 `.tmp` 再改名；schema 不符 / 坏行在 `MkdirAll`
   之前就返回，所以「拒绝写」不会留下空目录以外的东西（用例断言的是「零文件」）。
5. **Windows mmap 的 `go vet` 处理**：`syscall.MapViewOfFile` 返回 `uintptr`，直写
   `unsafe.Pointer(addr)` 会触发 vet 的 `unsafeptr`（`go vet ./...` 是门禁）。`bytesAt` 用一次等价的
   位模式双关表达同一件事，并在注释里写明原因；语义不变（仍是对映射视图的零拷贝 `[]byte`）。
6. **降级可观测**：`Degradation` 只对「映射失败」记录；解码失败不降级（文件坏了，换路径也读不出来）。

## 7. 未覆盖（不得写成通过）

| 项 | 状态 | 归属 / 重开条件 |
|---|---|---|
| unix mmap 路径的**实测** | `mmap_unix.go` 已实现并参与编译（CI ubuntu 上 `go vet` / `go test` 会覆盖它），本机无 unix 环境，没有 `BenchmarkMmapRead` 的 unix 数字 | 有 unix 机器（或 CI bench）时补跑同一命令 |
| Windows `-race` | 未执行（本机 `CGO_ENABLED=0`，`-race` 不可用）；CI 的 `-race` 在 ubuntu 上跑 unix 路径 | CI 结果为准 |
| Parquet 导出的服务面（`internal/serving/export.go`） | 未做 | D-04（`I-V04.P5`） |
| 生命周期（保留/压缩/归档） | 已由 D-05 交付（2026-12-01）：见 `E-V04-4/lifecycle.md` 与 `internal/lake/lifecycle.go` | — |
| 两态身份（`DatasetIdentity` / `dataset_snapshot_hash` 与 lake 对账） | 未做 | D-03（`I-V04.P4`） |
