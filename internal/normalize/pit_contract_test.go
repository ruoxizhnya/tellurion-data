package normalize

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPITContract 是 `I-V16.P4` / `E-V16-3` 的判据。
//
// 设计 §3 写的命令是 `go test ./internal/schema -run TestPITContract -v`，
// 但 `I-V16.P4` 的实现落点是 `internal/normalize/pit.go`（schema 包的
// `visible_at.go` 归 W0，且 `GateClass` 三集合不许改），因此判据在
// `internal/normalize` 执行：
//
//	go test ./internal/normalize -run TestPITContract -v
func TestPITContract(t *testing.T) {
	asOf := utc(2026, 2, 10)
	cal := testCalendar{closed: map[string]bool{"2026-02-01": false}}

	t.Run("three times pick the earliest visible instant", func(t *testing.T) {
		got, err := ResolveKnowledgeTimes(KnowledgeTimes{
			AnnouncedAt: utc(2026, 1, 5),
			EffectiveAt: utc(2026, 2, 1),
			RevisedAt:   utc(2026, 1, 10),
		}, asOf, cal)
		require.NoError(t, err)
		assert.True(t, got.VisibleAt.Equal(utc(2026, 1, 5)), "可见时刻取最早，不是修订日/生效日")
		assert.Equal(t, FieldAnnouncedAt, got.Basis)
		assert.True(t, got.EffectiveKnown)
		assert.False(t, got.Degraded)
		assert.Empty(t, got.Normalized, "全 UTC 输入不该有归一化留痕")
	})

	t.Run("revised before announced is refused", func(t *testing.T) {
		_, err := ResolveKnowledgeTimes(KnowledgeTimes{
			AnnouncedAt: utc(2026, 1, 5),
			RevisedAt:   utc(2026, 1, 1),
		}, asOf, cal)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrPITTimeInvalid)
		assert.Contains(t, err.Error(), string(FieldRevisedAt))
		assert.Contains(t, err.Error(), string(FieldAnnouncedAt))
	})

	t.Run("effective before announced is refused (no lookahead)", func(t *testing.T) {
		_, err := ResolveKnowledgeTimes(KnowledgeTimes{
			AnnouncedAt: utc(2026, 2, 5),
			EffectiveAt: utc(2026, 2, 1),
		}, asOf, cal)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrPITTimeInvalid)
		assert.Contains(t, err.Error(), string(FieldEffectiveAt))
	})

	t.Run("non-UTC input is normalised and traced", func(t *testing.T) {
		shanghai := time.FixedZone("CST", 8*3600)
		announced := time.Date(2026, 1, 5, 8, 0, 0, 0, shanghai)
		got, err := ResolveKnowledgeTimes(KnowledgeTimes{
			AnnouncedAt: announced,
			EffectiveAt: utc(2026, 2, 1),
		}, asOf, cal)
		require.NoError(t, err)
		assert.True(t, got.VisibleAt.Equal(announced), "归一化只改表示，不改瞬时")
		assert.Equal(t, time.UTC, got.VisibleAt.Location())
		require.Len(t, got.Normalized, 1, "非 UTC 输入必须留痕")
		assert.Contains(t, got.Normalized[0], string(FieldAnnouncedAt))
	})

	t.Run("missing effective_at degrades explicitly", func(t *testing.T) {
		got, err := ResolveKnowledgeTimes(KnowledgeTimes{
			AnnouncedAt: utc(2026, 1, 5),
			RevisedAt:   utc(2026, 1, 10),
		}, asOf, cal)
		require.NoError(t, err)
		assert.True(t, got.Degraded, "缺 effective_at 必须显式降级，不得静默通过")
		assert.NotEmpty(t, got.Degradation)
		assert.False(t, got.EffectiveKnown)
		assert.True(t, got.VisibleAt.Equal(utc(2026, 1, 5)), "降级不等于拿 announced_at 顶替生效日")
		assert.Equal(t, FieldAnnouncedAt, got.Basis)
	})

	t.Run("future knowledge time is refused", func(t *testing.T) {
		_, err := ResolveKnowledgeTimes(KnowledgeTimes{AnnouncedAt: utc(2026, 3, 1)}, asOf, cal)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrPITTimeInvalid)
		assert.Contains(t, err.Error(), string(FieldAnnouncedAt))
	})

	t.Run("effective_at on a non-trading day is refused", func(t *testing.T) {
		closed := testCalendar{closed: map[string]bool{"2026-02-01": true}}
		_, err := ResolveKnowledgeTimes(KnowledgeTimes{
			AnnouncedAt: utc(2026, 1, 5),
			EffectiveAt: utc(2026, 2, 1),
		}, asOf, closed)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrPITTimeInvalid)
		assert.Contains(t, err.Error(), string(FieldEffectiveAt))
	})

	t.Run("missing announced_at is refused", func(t *testing.T) {
		_, err := ResolveKnowledgeTimes(KnowledgeTimes{EffectiveAt: utc(2026, 2, 1)}, asOf, cal)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrPITTimeMissing)
		assert.Contains(t, err.Error(), string(FieldAnnouncedAt))
	})

	t.Run("zero as_of and missing calendar are refused", func(t *testing.T) {
		_, err := ResolveKnowledgeTimes(KnowledgeTimes{AnnouncedAt: utc(2026, 1, 5)}, time.Time{}, cal)
		require.Error(t, err)

		_, err = ResolveKnowledgeTimes(KnowledgeTimes{AnnouncedAt: utc(2026, 1, 5)}, asOf, nil)
		assert.ErrorIs(t, err, ErrPITCalendarMissing)
	})
}

// testCalendar 是注入式日历：`closed` 里标 true 的日期不是交易日。
type testCalendar struct {
	closed map[string]bool
}

func (c testCalendar) IsTradingDay(day time.Time) bool {
	return !c.closed[day.UTC().Format("2006-01-02")]
}

func utc(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
