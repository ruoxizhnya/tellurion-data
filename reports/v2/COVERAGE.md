# reports/v2 · 证据登记（COVERAGE）

> 本文件由门禁 `go test ./internal/repoguard -run TestV2Evidence -v` 读取，不是给人看的说明文。
> 规则（R-A..R-E）实现在 `internal/repoguard/v2_evidence_test.go`，格式约定如下：
>
> - `## [R]/[Q] 登记项`：W1 期只登记**报告/查询类**。每个 E-ID 必须有 `reports/v2/<E-ID>/`，
>   目录内至少一个 `*.md` / `*.csv` / `metrics.json`（文件内出现该 E-ID 字样）与非空 `mutation.log`；
>   尚未产出时用 `UNCOVERED.md` 替代产物，该文件必须含「原因」与「重开条件」两段。
> - `## [T] 存量证据目录`：纯单测类，产物由 `go test -run` 自身守护，同样要求 `mutation.log` 含 R-E 四要素。
> - `mutation.log` 必须同时含 R-E 四要素：改坏后的失败证据（非零 exit + FAIL）、还原前后的两处
>   SHA256、逐字节一致的声明、复绿的退出码。缺任一即红 —— 只写一句「声称通过」等于没有验证。
>   确实未开工的条目另走一条出口：log 写「未执行」且同目录 `UNCOVERED.md` 含「原因」与「重开条件」。
> - 声明 `none` 时必须在同一小节紧跟一行 `理由：…`（`none` 只约束 `[R]/[Q]` 登记项）。
> - 「存在」以 git 索引为准（`git ls-files`），工作区未入库草稿不计入，避免凭别人在途草稿真假绿。

## [R]/[Q] 登记项

- `E-V04-3` — D-02 宽表 boot（hypertable 证据：`explain.txt` + `report.md`），当前未覆盖
- `E-V05-1` — D-09 数据目录矩阵（`coverage-matrix.csv` + `report.md`，已交付）
- `E-V05-3` — D-11 成本账本（`cost-ledger.csv` + `report.md`，已交付）
- `E-V16-1` — D-15 数据宽度矩阵（`width-matrix.csv`），当前未覆盖
- `E-V21-2` — D-07 一致性审计（`consistency.md`），当前未覆盖
- `E-V44-1` — D-21/D-22 湖与宽表真实证据（`lake-roundtrip.md` 等），当前未覆盖

## [T] 存量证据目录

- `E-V23-3` — W0 双时点落 schema（`TestVisibleAt` 破坏验证留痕），产物为单测本身
- `E-V30-3` — W0 读面 PIT 闸门（`TestPITGate` 破坏验证留痕），产物为单测本身
- `E-V04-1` — W1-03 列式依赖钉版（`vendor.md` = 版本/go.sum/依赖面实测 + ADR-051↔go.mod 一致性断言，
  `mutation.log` = 两轮改坏应红/逐字节还原复绿，`bench-mmap.txt` = 库级 mmap 阈值探针：B/op ≈0.2% ≪ 50%）；
  `internal/lake` 里的正式 `BenchmarkMmapRead`、`TestParquetRoundTrip`、`TestMmapEquivalence` 待 D-01 落地，
  届时在同一目录补产物

> 备注：以上两项是 W0 已入库的单测类证据（`mutation.log` 已随 `4701bdf` 入库），
> 不属于 W1 的 `[R]/[Q]` 登记范围，但目录真实存在，故显式登记以免被 R-D 判为「有目录没登记」。
> `E-V04-1` 同属「目录真实存在就必须登记」的情形：它的 `[T]` 定级来自设计验收矩阵
> （`v2-0-implementation-design.md` §3「导出 hash 稳定」），W1-03 只交付钉版那一半。
