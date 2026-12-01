package ingest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func governanceMaster(symbols ...string) GovernanceMaster {
	known := map[string]bool{}
	for _, symbol := range symbols {
		known[symbol] = true
	}
	return func(symbol string) bool { return known[symbol] }
}

func governanceItems() []DataItem {
	penaltyAt := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	unlockAt := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	otherAt := time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)
	return []DataItem{
		{
			Symbol:    "600519.SH",
			TradeTime: penaltyAt,
			Data: map[string]interface{}{
				"ann_id":    "P-1",
				"ann_title": "关于收到行政处罚决定书的公告",
				"pdf_url":   "https://example.test/P-1.pdf",
			},
		},
		{
			Symbol:    "000001.SZ",
			TradeTime: unlockAt,
			Data: map[string]interface{}{
				"ann_id":    "U-1",
				"ann_title": "关于限售股解禁的提示性公告",
			},
		},
		{
			Symbol:    "000001.SZ",
			TradeTime: otherAt,
			Data: map[string]interface{}{
				"ann_id":    "X-1",
				"ann_title": "2026 年年度报告",
			},
		},
	}
}

func newGovernanceRegistry(t *testing.T, source announcementSource, master GovernanceMaster) *Registry {
	t.Helper()
	adapter := NewGovernanceAdapter(WithGovernanceSource(source), WithGovernanceMaster(master))
	require.True(t, adapter.Enabled(), "注入源后治理 adapter 必须启用")
	reg := NewRegistry()
	require.NoError(t, reg.Register(adapter))
	return reg
}

func governanceRequest() FetchRequest {
	return FetchRequest{
		DataType:  DataTypeAnnounce,
		Symbols:   []string{"600519.SH", "000001.SZ"},
		StartDate: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		EndDate:   time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC),
	}
}

// 两类事件可解析并落库（经 ETL 闸门与写面 port）；无关公告被跳过。
func TestGovernanceSource(t *testing.T) {
	source := newFakeAdapter("juchao", DataTypeAnnounce, validDecl(DataTypeAnnounce), governanceItems()...)
	reg := newGovernanceRegistry(t, source, governanceMaster("600519.SH", "000001.SZ"))
	store := &fakeStore{}
	pipeline := NewETLPipeline(reg, store).WithClock(func() time.Time {
		return time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	})

	result, err := pipeline.Process(context.Background(), governanceRequest(), GovernanceNormalizer)
	require.NoError(t, err)
	assert.Equal(t, 2, result.Persisted, "处罚与解禁两类事件都应落库")
	assert.Equal(t, DataTypeAnnounce, store.dataType)
	require.Len(t, store.points, 2)

	bySymbol := map[string]UnifiedDataPoint{}
	for _, point := range store.points {
		bySymbol[point.Symbol] = point
	}
	penalty := bySymbol["600519.SH"]
	assert.Equal(t, "governance_penalty", penalty.Data["ann_type"])
	assert.Equal(t, "P-1", penalty.Data["ann_id"])
	require.NotNil(t, penalty.VisibleAt, "公告时间必须被写侧闸门落成 VisibleAt（非 nil）")
	assert.False(t, penalty.VisibleAt.IsZero(), "公告时间必须被写侧闸门落成 VisibleAt")
	unlock := bySymbol["000001.SZ"]
	assert.Equal(t, "governance_unlock", unlock.Data["ann_type"])
	assert.Equal(t, "U-1", unlock.Data["ann_id"])
}

// 源成功但没有治理事件：是「没有事件」，不是「源不可用」。
func TestGovernanceSourceEmptyIsAvailable(t *testing.T) {
	unrelated := DataItem{
		Symbol:    "600519.SH",
		TradeTime: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC),
		Data:      map[string]interface{}{"ann_id": "X-1", "ann_title": "年度报告"},
	}
	source := newFakeAdapter("juchao", DataTypeAnnounce, validDecl(DataTypeAnnounce), unrelated)
	adapter := NewGovernanceAdapter(WithGovernanceSource(source), WithGovernanceMaster(governanceMaster("600519.SH")))

	resp, err := adapter.Fetch(context.Background(), governanceRequest())
	require.NoError(t, err)
	assert.Empty(t, resp.Items)
	assert.Equal(t, true, resp.Metadata["governance_available"])
	assert.Equal(t, 0, resp.Metadata["governance_events"])
}

// 缺主数据：整批拒绝，写面零调用。
func TestGovernanceSourceRejectsMissingMaster(t *testing.T) {
	source := newFakeAdapter("juchao", DataTypeAnnounce, validDecl(DataTypeAnnounce), governanceItems()...)
	reg := newGovernanceRegistry(t, source, governanceMaster("000001.SZ")) // 600519.SH 不在主数据
	store := &fakeStore{}
	pipeline := NewETLPipeline(reg, store).WithClock(func() time.Time { return time.Now() })

	_, err := pipeline.Process(context.Background(), governanceRequest(), GovernanceNormalizer)
	require.ErrorIs(t, err, ErrGovernanceMasterMissing)
	assert.Zero(t, store.calls, "缺主数据必须拒绝入库，不得调用写面")
}

// 缺公告时间：整批拒绝。
func TestGovernanceSourceRejectsMissingTime(t *testing.T) {
	badTime := DataItem{
		Symbol: "600519.SH",
		Data: map[string]interface{}{
			"ann_id":    "P-2",
			"ann_title": "关于收到警示函的公告",
		},
	}
	source := newFakeAdapter("juchao", DataTypeAnnounce, validDecl(DataTypeAnnounce), badTime)
	reg := newGovernanceRegistry(t, source, governanceMaster("600519.SH"))
	store := &fakeStore{}
	pipeline := NewETLPipeline(reg, store).WithClock(func() time.Time { return time.Now() })

	_, err := pipeline.Process(context.Background(), governanceRequest(), GovernanceNormalizer)
	require.ErrorIs(t, err, ErrGovernanceTimeMissing)
	assert.Zero(t, store.calls, "缺时间必须拒绝入库，不得调用写面")
}

// 源失败：必须给出「不可用」标记，而不是空列表成功。
func TestGovernanceSourceFailureIsUnavailable(t *testing.T) {
	source := newFakeAdapter("juchao", DataTypeAnnounce, validDecl(DataTypeAnnounce))
	source.err = errors.New("upstream reset")
	reg := newGovernanceRegistry(t, source, governanceMaster("600519.SH"))
	store := &fakeStore{}
	pipeline := NewETLPipeline(reg, store).WithClock(func() time.Time { return time.Now() })

	_, err := pipeline.Process(context.Background(), governanceRequest(), GovernanceNormalizer)
	require.ErrorIs(t, err, ErrGovernanceUnavailable)
	var sourceErr *GovernanceSourceError
	require.True(t, errors.As(err, &sourceErr), "错误必须是可识别的 SourceError，得到 %T", err)
	assert.Equal(t, "unavailable", sourceErr.Availability())
	assert.Zero(t, store.calls, "源不可用时不得把空结果写库")
}

func TestGovernanceEventFields(t *testing.T) {
	for _, kind := range []string{GovernanceEventPenalty, GovernanceEventUnlock} {
		fields := GovernanceEventFields(kind)
		require.NotEmpty(t, fields, "两类事件都必须有字段清单")
		required := map[string]bool{}
		for _, field := range fields {
			if field.Required {
				required[field.Name] = true
			}
		}
		for _, name := range []string{"ann_id", "symbol", "ann_title", "ann_time", "ann_type"} {
			assert.True(t, required[name], "%s 事件必须要求 %s", kind, name)
		}
	}
	assert.Nil(t, GovernanceEventFields("unknown"))
}

func TestClassifyGovernanceTitle(t *testing.T) {
	cases := []struct {
		title string
		kind  string
		ok    bool
	}{
		{"关于收到行政处罚决定书的公告", GovernanceEventPenalty, true},
		{"关于限售股解禁的提示性公告", GovernanceEventUnlock, true},
		{"关于收到警示函的公告", GovernanceEventPenalty, true},
		{"2026 年年度报告", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		kind, ok := ClassifyGovernanceTitle(tc.title)
		assert.Equal(t, tc.ok, ok, tc.title)
		assert.Equal(t, tc.kind, kind, tc.title)
	}
}

// governance 已登记进 builtinSpecs：注册门通过、名字在清单里。
func TestGovernanceConnectorRegistered(t *testing.T) {
	reg := NewRegistry()
	require.NoError(t, RegisterConnectors(reg, Transports{}))
	assert.Contains(t, reg.Names(), "governance")
	decl, err := reg.DeclarationFor(DataTypeAnnounce)
	require.NoError(t, err)
	assert.Equal(t, "ann_time", decl.VisibleField)
	assert.Equal(t, DataTypeAnnounce, decl.DataType)
}
