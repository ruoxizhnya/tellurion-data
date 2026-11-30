package catalog

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// evidenceMatrix 是 E-V05-1 的交付产物路径（相对仓根）。
const evidenceMatrix = "reports/v2/E-V05-1/coverage-matrix.csv"

// catalogRepoRoot 返回仓根：本文件在 <root>/internal/catalog/ 下。
func catalogRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok, "runtime.Caller 失败")
	root, err := filepath.Abs(filepath.Join(filepath.Dir(file), "..", ".."))
	require.NoError(t, err)
	return root
}

// parseCSV 把渲染结果解析成二维表（带行列号断言，失败时能指到第几行）。
func parseCSV(t *testing.T, text string) [][]string {
	t.Helper()
	rows, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	require.NoError(t, err)
	return rows
}

// TestCoverageMatrix 是 E-V05-1 的门禁：24 项、九列非空、CSV 25 行、
// 缺项显式、重复键拒绝，且入库的矩阵与 `Entries()` 逐字节一致（防漂移）。
func TestCoverageMatrix(t *testing.T) {
	reg := DefaultRegistry()

	// ① 条目数 == 24，且每行九列非空（允许「未接入」字样，不允许空白）。
	require.Equal(t, RequiredAssetCount, reg.Len())
	for _, e := range reg.Entries() {
		require.NoError(t, e.Validate(), "目录行 %q 不合格", e.Key)
		for i, v := range e.NineColumns() {
			assert.NotEmpty(t, strings.TrimSpace(v), "%s 的第 %d 列为空", e.Key, i+1)
		}
		assert.NotEmpty(t, strings.TrimSpace(e.Gap), "%s 缺缺口列", e.Key)
		assert.NotEmpty(t, strings.TrimSpace(e.Batch), "%s 缺计划批次列", e.Key)
	}

	// ② 缺项必须显式：未接入的行的字段列就是 Unregistered，且缺口不是「无」。
	missing := 0
	for _, e := range reg.Entries() {
		if e.Coverage != CoverageMissing {
			continue
		}
		missing++
		assert.Equal(t, Unregistered, e.Fields, "%s 标了未接入但字段列未写「未接入」", e.Key)
		assert.NotEqual(t, "无", e.Gap, "%s 标了未接入却没写缺口原因", e.Key)
		assert.NotEqual(t, "—", e.Batch, "%s 标了未接入却没写计划批次", e.Key)
	}
	assert.Positive(t, missing, "24 项里至少要有一项如实标未接入（否则矩阵失去缺口表达力）")

	// ③ CSV 行数 == 25（表头 + 24 行），每行列数固定且无空单元格。
	rows := parseCSV(t, reg.CSV())
	require.Len(t, rows, RequiredAssetCount+1, "coverage-matrix.csv 应为表头 + 24 行")
	require.Equal(t, csvHeader, rows[0], "表头列序漂移")
	for i, row := range rows[1:] {
		require.Len(t, row, len(csvHeader), "第 %d 行列数不符", i+2)
		for j, cell := range row {
			assert.NotEmpty(t, strings.TrimSpace(cell), "第 %d 行第 %d 列为空", i+2, j+1)
		}
	}

	// ④ 重复键注册失败（后者不覆盖前者）。
	entries := Entries()
	_, err := NewRegistry(append(entries, entries[0]))
	require.Error(t, err)
	require.ErrorIs(t, err, ErrDuplicateAsset)

	// ⑤ 入库的矩阵必须与 Entries() 渲染结果逐字节一致：改表不重生成即红。
	committed, err := os.ReadFile(filepath.Join(catalogRepoRoot(t), evidenceMatrix))
	require.NoError(t, err, "缺少证据产物 %s", evidenceMatrix)
	assert.Equal(t, reg.CSV(), string(committed),
		"%s 与 internal/catalog 的 Entries() 漂移：改表后必须重生成矩阵再提交", evidenceMatrix)
}

// TestUnregisteredRejected 是「未登记数据拒绝进特征」的门禁。
func TestUnregisteredRejected(t *testing.T) {
	// 已登记键放行。
	require.NoError(t, EnsureRegistered("ohlcv_daily"))

	// 未登记键必须报 ErrUnregistered，而不是默认放行。
	err := EnsureRegistered("shadow_feature")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUnregistered)

	// 空键/空白键同样拒（TrimSpace 后仍是未登记）。
	require.ErrorIs(t, EnsureRegistered(""), ErrUnregistered)
	require.ErrorIs(t, EnsureRegistered("  "), ErrUnregistered)

	// Lookup 不得把未登记键当成存在。
	_, ok := Lookup("shadow_feature")
	assert.False(t, ok)
}
