package serving

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// DATA-V2-DATA-VERSION-SEMANTICS：data_version 必须由数据内容 / 批次派生、
// 可复算、稳定。四条用例就是这四个词的机械判据。
//
// 批次坐标由 `store.DataVersion` 给出（`<freq>:<watermark>+n=<rows>`），
// aggregator 在它后面追加内容指纹 `#c=<sha256 前 16 位>`。

func resolveOnce(t *testing.T, h *harness) ResolveResult {
	t.Helper()
	res, err := h.agg.Resolve(context.Background(), baseRequest())
	require.NoError(t, err)
	return res
}

func TestDataVersion_StableAcrossResolves(t *testing.T) {
	h := newHarness(t)

	first := resolveOnce(t, h)
	time.Sleep(5 * time.Millisecond) // 真实时钟推进：值不得随查询时刻变
	second := resolveOnce(t, h)

	require.NotEmpty(t, first.Metadata.DataVersion)
	require.Equal(t, first.Metadata.DataVersion, second.Metadata.DataVersion,
		"同数据两次 resolve 必须同 data_version")
	require.Contains(t, first.Metadata.DataVersion, "#c=",
		"data_version 必须带内容指纹段，否则「改一行」不可见")
	require.True(t, IsRegisteredDataVersion(first.Metadata.DataVersion),
		"store 形状的批次坐标 + 内容指纹必须可解析：%s", first.Metadata.DataVersion)
}

func TestDataVersion_ChangesOnRowEdit(t *testing.T) {
	h := newHarness(t)
	before := resolveOnce(t, h)

	// 同一个批次的同一天，只改一行的收盘价：行数、水位、票池全不变。
	h.bars.bars[0].Close = h.bars.bars[0].Close + 0.5
	after := resolveOnce(t, h)

	require.NotEqual(t, before.Metadata.DataVersion, after.Metadata.DataVersion,
		"改一行行情必须改变 data_version（否则同 hash 会指向不同内容）")
	require.NotEqual(t, before.Hash, after.Hash, "hash 是 data_version 的函数，也必须变")
}

func TestDataVersion_ChangesOnUniverseEdit(t *testing.T) {
	h := newHarness(t)
	before := resolveOnce(t, h)

	// 票池扩一只：同一批次、同一窗口，参与解析的集合变了。
	h.uni.symbols = []string{"600000.SH", "600001.SH"}
	h.bars.bars = append(h.bars.bars, dailyBar("600001.SH", utcDay(2026, 10, 22), 20))
	after := resolveOnce(t, h)

	require.NotEqual(t, before.Metadata.DataVersion, after.Metadata.DataVersion,
		"票池变化必须改变 data_version")
}

func TestDataVersion_NotTimeDerived(t *testing.T) {
	h := newHarness(t)
	res := resolveOnce(t, h)
	ds, err := h.agg.Snapshot(res.Hash)
	require.NoError(t, err)

	// 值 = 批次坐标 + 同一批行算出的内容指纹（与查询时刻、日切无关）。
	// 期望值在这里独立算出，不回调被断言的实现：时间 / 日切派生的实现会红。
	time.Sleep(5 * time.Millisecond)
	sum := sha256.Sum256([]byte(strings.Join(ds.Metadata.Universe, "\x1f") + "\x00" + ds.Digest))
	want := h.ver.version + "#c=" + hex.EncodeToString(sum[:])[:16]
	require.Equal(t, want, res.Metadata.DataVersion,
		"data_version 必须可复算为「批次坐标 + 内容指纹」；时钟推进一天不得改变它")

	// 日切日期不得出现在版本里（把实现换成 `time.Now()` / 日切日期的绊线）。
	require.NotContains(t, res.Metadata.DataVersion, time.Now().UTC().Format("2006-01-02"),
		"data_version 不得由日切时钟派生")
	require.NotContains(t, ds.Metadata.DataVersion, time.Now().UTC().Format("2006-01-02"))
}

func TestParseDataVersion(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		ok    bool
		freq  string
		rows  int64
		water string
	}{
		{"daily", "1d:2026-10-22+n=2#c=0123456789abcdef", true, "1d", 2, "2026-10-22"},
		{"minute keeps zone", "1m:2026-10-22 09:31:00+08+n=9#c=fedcba9876543210", true, "1m", 9, "2026-10-22 09:31:00+08"},
		{"no content fingerprint", "1d:2026-10-22+n=2", false, "", 0, ""},
		{"short fingerprint", "1d:2026-10-22+n=2#c=0123", false, "", 0, ""},
		{"uppercase fingerprint", "1d:2026-10-22+n=2#c=0123456789ABCDEF", false, "", 0, ""},
		{"unknown frequency", "7m:2026-10-22+n=2#c=0123456789abcdef", false, "", 0, ""},
		{"missing count", "1d:2026-10-22#c=0123456789abcdef", false, "", 0, ""},
		{"empty count", "1d:2026-10-22+n=#c=0123456789abcdef", false, "", 0, ""},
		{"empty watermark", "1d:+n=2#c=0123456789abcdef", false, "", 0, ""},
		{"blank", "   ", false, "", 0, ""},
		{"count overflows int64", "1d:2026-10-22+n=99999999999999999999#c=0123456789abcdef", false, "", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseDataVersion(tc.raw)
			require.Equal(t, tc.ok, ok, "raw=%q", tc.raw)
			require.Equal(t, tc.ok, IsRegisteredDataVersion(tc.raw))
			if !ok {
				return
			}
			require.Equal(t, tc.freq, got.Frequency)
			require.Equal(t, tc.water, got.Watermark)
			require.Equal(t, tc.rows, got.Rows)
			require.Len(t, got.ContentFingerprint, 16)
		})
	}
}

// 兼容性：15m 不物化，批次坐标用 1m 表的水位，登记形状允许 15m 只是防御性
// （`store.DataVersion` 今天不会产出它）。
func TestParseDataVersion_15mShape(t *testing.T) {
	v, ok := ParseDataVersion("15m:2026-10-22 15:00:00+08+n=3#c=0123456789abcdef")
	require.True(t, ok)
	require.Equal(t, "15m", v.Frequency)
}

// 空 digest 不是错误输入：它表示「这批行按确定性编码没有字节」，指纹仍可算。
// 形状校验归 ParseDataVersion（导出面据此标「未登记」），compose 不重复判。
func TestComposeDataVersion_EmptyDigest(t *testing.T) {
	got := composeDataVersion("1d:2026-10-22+n=1", []string{"600000.SH"}, "")
	require.True(t, IsRegisteredDataVersion(got))
}

// 内容指纹必须区分「票池不同但行相同」与「行不同票池相同」。
func TestComposeDataVersion_SeparatesUniverseFromRows(t *testing.T) {
	a := composeDataVersion("1d:2026-10-22+n=1", []string{"600000.SH"}, "digest")
	b := composeDataVersion("1d:2026-10-22+n=1", []string{"600001.SH"}, "digest")
	require.NotEqual(t, a, b)

	c := composeDataVersion("1d:2026-10-22+n=1", []string{"600000.SH"}, "other")
	require.NotEqual(t, a, c)
}
