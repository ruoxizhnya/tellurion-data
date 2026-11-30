package schema_test

// D-15（`I-V16.P2`）宽度矩阵的对账守卫。
//
// 矩阵是**给人查的**产物（`reports/v2/E-V16-1/width-matrix.csv`），不是口号：
// 本用例把它的每一行钉在 DDL 上——「已接入」的落点必须在 `Statements()` 里
// 真的存在，否则矩阵就是在替一张没有列的表作证（E-V16-1 的宽度半边正是靠
// 这条闸翻绿，而不是靠文件存在）。
//
// 纪律：
//   - CSV 不许有空单元格（空值既不是「已接入」也不是「未接入」，是没填）；
//   - 「是否接入」只有两个取值：`已接入` / `未接入`（`未接入` 的落点写 `-`）；
//   - 四类资产（两融/解禁/质押/ETF 份额）各自必须有「已接入」与「未接入」行
//     ——只有已接入 = 没标缺失；只有未接入 = 没补任何列。

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"tellurion-data/internal/schema"
)

const (
	widthMatrixPath = "../../reports/v2/E-V16-1/width-matrix.csv"
	widthConnected  = "已接入"
	widthMissing    = "未接入"
)

// widthAssets 是 D-15 点名的四类资产（外加股本三列所在的日频估值 assets）。
var widthAssets = []string{"两融", "解禁", "质押", "ETF份额"}

func readWidthMatrix(t *testing.T) [][]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(widthMatrixPath))
	require.NoError(t, err, "宽度矩阵必须入库：%s", widthMatrixPath)
	r := csv.NewReader(strings.NewReader(string(raw)))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	return rows
}

func TestWidthMatrix(t *testing.T) {
	rows := readWidthMatrix(t)
	require.GreaterOrEqual(t, len(rows), 1+len(widthAssets)*2, "四类资产各有登记行")

	header := rows[0]
	require.Equal(t, []string{"资产", "字段", "是否接入", "落点", "来源"}, header)

	ddl := marketStatementsBlob()
	connected := map[string]int{}
	missing := map[string]int{}

	for i, row := range rows[1:] {
		line := i + 2
		require.Len(t, row, len(header), "第 %d 行与表头列数不等", line)
		for j, cell := range row {
			require.NotEqual(t, "", strings.TrimSpace(cell), "第 %d 行第 %d 列是空单元格（空值不是状态）", line, j+1)
		}
		asset, field, state, point, source := row[0], row[1], row[2], row[3], row[4]
		require.NotEmpty(t, strings.TrimSpace(source), "第 %d 行缺来源端点", line)

		switch state {
		case widthConnected:
			connected[asset]++
			require.True(t, strings.HasPrefix(point, "market."), "第 %d 行：已接入的落点必须是 market.<table>.<column>（实得 %q）", line, point)
			require.True(t, ddlHasColumn(ddl, point), "第 %d 行：矩阵声称 %s.%s 已接入，但 Statements() 里没有这个落点 %q", line, asset, field, point)
		case widthMissing:
			missing[asset]++
			require.Equal(t, "-", point, "第 %d 行：未接入的行落点写 `-`（实得 %q）", line, point)
		default:
			t.Fatalf("第 %d 行：是否接入只能是 %q / %q（实得 %q）", line, widthConnected, widthMissing, state)
		}
	}

	for _, asset := range widthAssets {
		require.Greater(t, connected[asset], 0, "%s：至少一条已接入行（否则等于没补列）", asset)
		require.Greater(t, missing[asset], 0, "%s：至少一条未接入行（上游有而本仓不建的字段必须显式标缺失）", asset)
	}
}

// marketStatementsBlob 把 DDL 按表名归并成「表 → 该表全部语句」的文本，
// 供落点核对。ALTER 加列与 CREATE INDEX 都归到同一张表，因此
// `market.daily_basic.total_share` 这类只在 ALTER 里出现的列也能查到。
func marketStatementsBlob() map[string]string {
	tableRE := regexp.MustCompile(`market\.([a-z_]+)`)
	blob := map[string]string{}
	for _, stmt := range schema.Statements() {
		seen := map[string]bool{}
		for _, m := range tableRE.FindAllStringSubmatch(stmt, -1) {
			if seen[m[1]] {
				continue
			}
			seen[m[1]] = true
			blob[m[1]] += "\n" + stmt
		}
	}
	return blob
}

// ddlHasColumn 核对 `market.<table>.<column>` 是否真实存在于该表的 DDL 文本里
// （按标识符边界匹配，避免 `share` 命中 `share_type` 这类前缀误判）。
func ddlHasColumn(blob map[string]string, point string) bool {
	parts := strings.Split(point, ".")
	if len(parts) != 3 || parts[0] != "market" {
		return false
	}
	text, ok := blob[parts[1]]
	if !ok {
		return false
	}
	colRE := regexp.MustCompile(`\b` + regexp.QuoteMeta(parts[2]) + `\b`)
	return colRE.MatchString(text)
}
