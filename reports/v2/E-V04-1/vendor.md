# E-V04-1 · 列式依赖钉版证据（`W1-03` / `V2-W1-03-PARQUET-VENDOR`）

- 采集日期：2026-12-01
- 仓：`tellurion-data`（`main`，基线提交 `8ffb707`）
- 决策载体：`tellurion-docs:docs/adr/adr-051-parquet-lake-vendor.md`（Status: Accepted）
- 本条产物性质：**依赖钉版证据 + mmap 阈值的库级可行性探针**。钉版部分见 §1~§4；阈值探针见 §5 与同目录
  `bench-mmap.txt`。`internal/lake` 内的正式 `BenchmarkMmapRead` / `TestMmapEquivalence` 仍由 D-01
  （`I-V04.P1`）落盘，判据同 ADR-051 §4.D4。

## 1. 钉死的版本

| 项 | 实测值 |
|---|---|
| module | `github.com/parquet-go/parquet-go` |
| version | `v0.33.0` |
| 发布时间 | `2026-11-28T17:33:07Z` |
| module sum | `h1:iDe13lcW6t0mnZWPqKqWccNa5GdP/L9GNNyzlr8JqNY=` |
| go.mod sum | `h1:zl2XMxzSXZ5UYGfTLK0kvW0ifgVMPJ6I+/zmNnsOSh4=` |
| 该 module 的 `go` 指令 | `1.26.0`（本仓 `go 1.26.11`，满足） |
| 拉取来源 | `https://proxy.golang.org`（`go list -m -json` 的 `Origin` 为 proxy，非 direct VCS） |
| 本机校验命令 | `go version go1.26.11 windows/amd64` |

`go list -m -json github.com/parquet-go/parquet-go` 原始输出：

```json
{
	"Path": "github.com/parquet-go/parquet-go",
	"Version": "v0.33.0",
	"Time": "2026-11-28T17:33:07Z",
	"Dir": "C:\\Users\\ruoxi\\go\\pkg\\mod\\github.com\\parquet-go\\parquet-go@v0.33.0",
	"GoMod": "C:\\Users\\ruoxi\\go\\pkg\\mod\\cache\\download\\github.com\\parquet-go\\parquet-go\\@v\\v0.33.0.mod",
	"GoVersion": "1.26.0",
	"Sum": "h1:iDe13lcW6t0mnZWPqKqWccNa5GdP/L9GNNyzlr8JqNY=",
	"GoModSum": "h1:zl2XMxzSXZ5UYGfTLK0kvW0ifgVMPJ6I+/zmNnsOSh4="
}
```

## 2. 引入面（`go.mod` / `go.sum` 实差）

`go list -m github.com/parquet-go/parquet-go` → `github.com/parquet-go/parquet-go v0.33.0`

`git diff --stat go.mod go.sum` → `go.mod | 8 ++++++++`、`go.sum | 26 ++++++++++++++++++++++++++`（34 行新增，0 删除）。

净增 8 行 require = 1 条 direct + 7 条 indirect：

| 行 | 归属 |
|---|---|
| `github.com/parquet-go/parquet-go v0.33.0` | direct（ADR-051 钉死的那一条） |
| `github.com/andybalholm/brotli v1.3.0` | indirect |
| `github.com/klauspost/compress v1.20.5` | indirect |
| `github.com/google/uuid v1.6.0` | indirect |
| `github.com/parquet-go/bitpack v1.1.1` | indirect |
| `github.com/parquet-go/jsonlite v1.5.7` | indirect |
| `github.com/pierrec/lz4/v4 v4.1.33` | indirect |
| `github.com/twpayne/go-geom v1.6.1` | indirect |

`golang.org/x/sys v0.48.0` 与 `google.golang.org/protobuf v1.36.12` 引入前已在 require 中，未因本次变动。

被否方案未混入：`go list -m all | Select-String "arrow"` → 零命中（ADR-051 §6 验收 2）。

## 3. tidier 锚点（ADR-051 §4.D5）

`go mod tidy` 会删掉"没有任何包 import"的 require，而 `internal/lake` 由 D-01 才落地。为使钉版在 D-01 开工前稳定存在，本仓曾新增 `tools/deps.go`：

```go
//go:build tools

package tools

import _ "github.com/parquet-go/parquet-go"
```

- 该文件不参与编译产物（`go build ./...` 不含它），`go mod tidy` 会因它保留 require（实测见 `mutation.log` 第二轮）。
- **D-01 已落地（2026-12-01）**：`internal/lake` 真正 import `github.com/parquet-go/parquet-go` 后，
  该锚点已按 ADR-051 §4.D5 的授权删除（"删除不属于决策变更"）；`go.mod` / `go.sum` 未动。

## 4. 一致性断言（ADR-051 ↔ `go.mod`，逐字节）

在 `tellurion-data` 仓根执行（`tellurion-docs` 为其同级目录）。脚本断言：**ADR-051 正文里每一处 `parquet-go/parquet-go vX.Y.Z` 都等于 `go.mod` 的该 require 行**（不是只比第一处）：

```powershell
# ADR-051 <-> tellurion-data go.mod version consistency assertion (W1-03 / E-V04-1)
# Run from the tellurion-data repo root; tellurion-docs is its sibling directory.
$ErrorActionPreference = 'Stop'
$root = (Get-Location).Path
$adrPath = Join-Path $root '..\tellurion-docs\docs\adr\adr-051-parquet-lake-vendor.md'
$pat = 'parquet-go/parquet-go v([0-9]+\.[0-9]+\.[0-9]+)'
$adrHits = Select-String -Path $adrPath -Pattern $pat -AllMatches
$modHit = Select-String -Path (Join-Path $root 'go.mod') -Pattern ('github\.com/' + $pat)
if (-not $adrHits) { Write-Host 'RED: version string not found in ADR-051'; exit 1 }
if (-not $modHit) { Write-Host 'RED: no parquet-go require line in data go.mod'; exit 1 }
$mod = $modHit[0].Matches[0].Groups[1].Value
$adr = @()
foreach ($h in $adrHits) { foreach ($m in $h.Matches) { $adr += $m.Groups[1].Value } }
$drift = @($adr | Where-Object { $_ -ne $mod })
if ($drift.Count -gt 0) { Write-Host ("RED: go.mod=$mod / ADR drifts=" + ($drift -join ',')); exit 1 }
Write-Host ("GREEN: $mod ({0} occurrences in ADR-051)" -f $adr.Count)
exit 0
```

结果：`GREEN: 0.33.0 (1 occurrences in ADR-051)`，退出码 0。破坏验证（改坏应红、逐字节还原后应绿）见同目录 `mutation.log`。

## 5. mmap 阈值（ADR-051 §4.D4）：已跑，实测达成

判据：`mmap 读 B/op < 堆读 B/op × 50%`。本条交付了一份**库级可行性探针**（临时 module，不入仓），
完整源码、原始输出与复跑命令见同目录 `bench-mmap.txt`。

| 路径 | B/op（三次实测） | 相对堆读 |
|---|---|---|
| 堆读（`os.ReadFile` + `bytes.Reader` + `OpenFile`） | 6,234,673 / 6,234,483 / 6,234,651 | 100% |
| mmap 读（`CreateFileMapping`+`MapViewOfFile` → `io.ReaderAt` + `OpenFile`） | 12,025 / 12,025 / 11,943 | **≈0.2%** |

数据集：200,000 行 × 4 列，落盘 6,212,036 字节；环境 `go1.26.11 windows/amd64`，parquet-go `v0.33.0`。
结论：**阈值达成**（≈0.2% ≪ 50%），ADR-051 的 mmap 零拷贝主张在本探针口径下**未被证伪**，无需触发回退分支。

同目录 `mutation.log` 覆盖的是本条的另一条可证伪判据（ADR-051 ↔ `go.mod` 版本一致性）。

> **2026-12-01 补记**：D-01 已交付 `internal/lake` 包内正式基准（真实数据 172,581 行、真实落湖文件
> 5,543,820 字节），mmap B/op ≈0.49% ≪ 50%，判据达成。正式数字见 `bench-mmap.txt` §1 与 `report.md` §4；
> 本节探针降为旁证。

## 6. 本条未覆盖的部分（不得写成通过）

| 项 | 状态 | 归属 |
|---|---|---|
| `internal/lake` 内的正式 `BenchmarkMmapRead` / `BenchmarkHeapRead`（同判据、真实数据、跨平台 mmap） | **已交付**（D-01）：`bench-mmap.txt` §1；unix 腿已实现未实测 | D-01 已收口；unix 实测待有 unix 环境 |
| `TestParquetRoundTrip` / `TestMmapEquivalence`（mmap 与堆读逐字节一致） | **已交付**（D-01）：实跑输出见 `report.md` §2 | D-01 已收口 |
| `TestExportParquet`（Parquet 导出） | **未覆盖**：`internal/serving` 未改 | D-04（`I-V04.P5`） |
