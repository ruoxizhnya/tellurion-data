# E-V04-1 · 列式依赖钉版证据（`W1-03` / `V2-W1-03-PARQUET-VENDOR`）

- 采集日期：2026-12-01
- 仓：`tellurion-data`（`main`，基线提交 `8ffb707`）
- 决策载体：`tellurion-docs:docs/adr/adr-051-parquet-lake-vendor.md`（Status: Accepted）
- 本条产物性质：**依赖钉版证据**。本条不执行 mmap 基准；`BenchmarkMmapRead` / `BenchmarkHeapRead` 的阈值产物 `bench-mmap.txt` 由 D-01（`I-V04.P1`）落盘，判据见 ADR-051 §4.D4。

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

`go mod tidy` 会删掉"没有任何包 import"的 require，而 `internal/lake` 由 D-01 才落地。为使钉版在 D-01 开工前稳定存在，本仓新增 `tools/deps.go`：

```go
//go:build tools

package tools

import _ "github.com/parquet-go/parquet-go"
```

- 该文件不参与编译产物（`go build ./...` 不含它），`go mod tidy` 会因它保留 require（实测见 `mutation.log` 第二轮）。
- D-01 让 `internal/lake` 真正 import 之后即可删除该锚点，删除不属于决策变更（ADR-051 §4.D5）。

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

## 5. 本条未覆盖的部分（不得写成通过）

| 项 | 状态 | 归属 |
|---|---|---|
| `BenchmarkMmapRead` / `BenchmarkHeapRead` 的 `B/op` 阈值（< 堆读 50%） | **未覆盖**：`internal/lake` 尚不存在，无被测代码 | D-01（`I-V04.P1`），判据 ADR-051 §4.D4 |
| `TestParquetRoundTrip` / `TestMmapEquivalence` | **未覆盖**：同上 | D-01 |
| `TestExportParquet`（Parquet 导出） | **未覆盖**：`internal/serving` 未改 | D-04（`I-V04.P5`） |
