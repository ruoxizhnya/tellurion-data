package serving

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/lake"
)

// lakeContentA 是一个合法的 64 位小写 hex（湖侧内容地址口径）。
const lakeContentA = "a07015fa861b149bf147efded67957a81b6edf869ac1e5340ca9ba2bac4315b0"

// fakeSink 是转正目标端的替身：分区内容地址存在内存里，可注入读写/回滚故障。
type fakeSink struct {
	mu         sync.Mutex
	partitions map[string]string
	currentErr error
	writeErr   error
	restoreErr error
	// readBack 非空时 Write 原样返回它（模拟目标读回与源不一致）。
	readBack string
	writes   int
	restores int
}

func sinkKey(p lake.Partition) string { return p.Dataset + "/" + p.From + "_" + p.To }

func (s *fakeSink) Current(_ context.Context, target lake.Partition) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.currentErr != nil {
		return "", s.currentErr
	}
	return s.partitions[sinkKey(target)], nil
}

func (s *fakeSink) Write(_ context.Context, source DatasetIdentity, target lake.Partition) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes++
	if s.writeErr != nil {
		return "", s.writeErr
	}
	content := source.LakeContentHash
	if s.readBack != "" {
		content = s.readBack
	}
	if s.partitions == nil {
		s.partitions = map[string]string{}
	}
	s.partitions[sinkKey(target)] = content
	return content, nil
}

func (s *fakeSink) Restore(_ context.Context, target lake.Partition, previous string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restores++
	if s.restoreErr != nil {
		return s.restoreErr
	}
	if previous == "" {
		delete(s.partitions, sinkKey(target))
		return nil
	}
	s.partitions[sinkKey(target)] = previous
	return nil
}

func (s *fakeSink) content(target lake.Partition) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.partitions[sinkKey(target)]
}

func promotionIdentity(t *testing.T) DatasetIdentity {
	t.Helper()
	calendar := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}
	meta := identityMetadata(calendar)
	id, err := meta.Identity(calendar, IdentitySampling{Rows: 4, Symbols: 2, Digest: "feedfacefeedface"})
	require.NoError(t, err)
	id.LakeContentHash = lakeContentA
	return id
}

func promotionTarget() lake.Partition {
	return lake.Partition{Dataset: "market.ohlcv_daily_qfq", From: "2026-10-22", To: "2026-10-23"}
}

func promotionRequest(id DatasetIdentity) PromotionRequest {
	return PromotionRequest{
		Source:    id,
		Target:    promotionTarget(),
		Direction: PromoteResearchToProduction,
		Operator:  "data-ops",
	}
}

func TestPromotionPath(t *testing.T) {
	ctx := context.Background()
	id := promotionIdentity(t)

	t.Run("转正成功：账目含源 hash 与目标分区，源与目标读回同 hash", func(t *testing.T) {
		sink := &fakeSink{}
		var alerts []PromotionRecord
		promoter, err := NewPromoter(PromoterOptions{
			Sink:  sink,
			Now:   func() time.Time { return utcDay(2026, 12, 1) },
			Alert: func(r PromotionRecord) { alerts = append(alerts, r) },
		})
		require.NoError(t, err)

		record, err := promoter.Promote(ctx, promotionRequest(id))
		require.NoError(t, err)
		require.Equal(t, PromotionSucceeded, record.Result)
		require.Equal(t, id.Hash, record.SourceHash)
		require.Equal(t, promotionTarget(), record.Target)
		require.Equal(t, "data-ops", record.Operator)
		require.Equal(t, lakeContentA, record.TargetHash)
		require.Equal(t, id.LakeContentHash, record.TargetHash, "源 hash 与目标读回 hash 必须相等")
		require.Empty(t, record.PreviousHash, "此前分区不存在")
		require.False(t, record.RolledBack)
		require.Empty(t, record.Error)
		require.Equal(t, record.StartedAt, record.FinishedAt, "时间只进账，不参与任何 hash")
		require.Equal(t, lakeContentA, sink.content(promotionTarget()))
		require.Empty(t, alerts, "成功不告警")

		records := promoter.ledger.Records()
		require.Len(t, records, 1)
		require.Equal(t, record, records[0])
		t.Logf("E-V21-3 转正：source=%s target=%s/%s..%s readback=%s result=%s",
			record.SourceHash, record.Target.Dataset, record.Target.From, record.Target.To,
			record.TargetHash, record.Result)
	})

	t.Run("目标写失败：回滚到转正前并告警", func(t *testing.T) {
		target := promotionTarget()
		sink := &fakeSink{partitions: map[string]string{sinkKey(target): "previous-content-hash"}}
		sink.writeErr = context.DeadlineExceeded
		var alerts []PromotionRecord
		promoter, err := NewPromoter(PromoterOptions{Sink: sink, Alert: func(r PromotionRecord) { alerts = append(alerts, r) }})
		require.NoError(t, err)

		record, err := promoter.Promote(ctx, promotionRequest(id))
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, PromotionFailed, record.Result)
		require.True(t, record.RolledBack)
		require.Equal(t, "previous-content-hash", record.PreviousHash)
		require.Equal(t, "previous-content-hash", sink.content(target), "分区必须回到转正前")
		require.Len(t, alerts, 1)
		require.Equal(t, 1, sink.restores)
		require.Equal(t, record, promoter.ledger.Records()[0])
	})

	t.Run("目标读回与源不一致：阻断并回滚", func(t *testing.T) {
		target := promotionTarget()
		sink := &fakeSink{partitions: map[string]string{sinkKey(target): "previous-content-hash"}}
		sink.readBack = "6864c3dc0e09e56064746930c98f1dcbbea0bf6e3af72388c9e0804bd4574cda"
		promoter, err := NewPromoter(PromoterOptions{Sink: sink})
		require.NoError(t, err)

		record, err := promoter.Promote(ctx, promotionRequest(id))
		require.ErrorIs(t, err, ErrIdentityMismatch)
		require.Equal(t, PromotionFailed, record.Result)
		require.True(t, record.RolledBack)
		require.Equal(t, "previous-content-hash", sink.content(target), "不一致不得留在目标分区")
	})

	t.Run("回滚也失败：账目同时留两条原因且不谎称已回滚", func(t *testing.T) {
		target := promotionTarget()
		sink := &fakeSink{partitions: map[string]string{sinkKey(target): "previous-content-hash"}}
		sink.writeErr = context.DeadlineExceeded
		sink.restoreErr = context.Canceled
		var alerts []PromotionRecord
		promoter, err := NewPromoter(PromoterOptions{Sink: sink, Alert: func(r PromotionRecord) { alerts = append(alerts, r) }})
		require.NoError(t, err)

		record, err := promoter.Promote(ctx, promotionRequest(id))
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.False(t, record.RolledBack)
		require.Contains(t, record.Error, "rollback failed")
		require.Len(t, alerts, 1, "回滚失败同样要告警")
	})

	t.Run("读目标分区失败：记账但不写不滚", func(t *testing.T) {
		sink := &fakeSink{currentErr: context.DeadlineExceeded}
		promoter, err := NewPromoter(PromoterOptions{Sink: sink})
		require.NoError(t, err)

		record, err := promoter.Promote(ctx, promotionRequest(id))
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, PromotionFailed, record.Result)
		require.Zero(t, sink.writes)
		require.Zero(t, sink.restores)
		require.Len(t, promoter.ledger.Records(), 1)
	})

	t.Run("前置不成立一律不碰目标端", func(t *testing.T) {
		cases := []struct {
			name    string
			mutate  func(*PromotionRequest)
			wantErr error
		}{
			{"反向方向", func(r *PromotionRequest) { r.Direction = PromoteProductionToResearch }, ErrPromotionDirection},
			{"方向未声明", func(r *PromotionRequest) { r.Direction = "" }, ErrPromotionDirection},
			{"缺操作者", func(r *PromotionRequest) { r.Operator = "  " }, ErrMissingParameter},
			{"目标坐标非法", func(r *PromotionRequest) {
				r.Target = lake.Partition{Dataset: "market.x", From: "2026-10-23", To: "2026-10-22"}
			}, ErrInvalidParameter},
			{"源缺身份", func(r *PromotionRequest) { r.Source = DatasetIdentity{} }, ErrIdentityMissing},
			{"源未登记湖侧内容", func(r *PromotionRequest) { r.Source.LakeContentHash = "" }, ErrIdentityIncomparable},
			{"目标越出身份窗口", func(r *PromotionRequest) { r.Target.From = "2026-10-21" }, ErrIdentityMismatch},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				sink := &fakeSink{}
				promoter, err := NewPromoter(PromoterOptions{Sink: sink})
				require.NoError(t, err)

				req := promotionRequest(id)
				tc.mutate(&req)
				record, err := promoter.Promote(ctx, req)
				require.ErrorIs(t, err, tc.wantErr)
				require.Empty(t, record.SourceHash, "前置失败不落账（没有发生写）")
				require.Zero(t, sink.writes)
				require.Zero(t, sink.restores)
				require.Empty(t, promoter.ledger.Records())
			})
		}
	})

	t.Run("Sink 缺失即拒绝构造", func(t *testing.T) {
		_, err := NewPromoter(PromoterOptions{})
		require.ErrorIs(t, err, ErrInvalidParameter)
	})
}

// TestBidirectionalExportIdentity 钉住 E-V21-1 的「双向」语义（I-V21.P2 的身份侧）：
// 导出包的身份与本包统一身份逐字节相同；生产反写研发被显式拒绝；hash 不一致时阻断。
//
// Parquet 导出与 lake 导入路径属 D-04（`I-V04.P5`），不在本用例里冒充。
func TestBidirectionalExportIdentity(t *testing.T) {
	ctx := context.Background()
	calendar := []time.Time{utcDay(2026, 10, 22), utcDay(2026, 10, 23)}
	meta := identityMetadata(calendar)
	id, err := meta.Identity(calendar, IdentitySampling{Rows: 4, Symbols: 2, Digest: "feedfacefeedface"})
	require.NoError(t, err)
	id.LakeContentHash = lakeContentA

	ds := Dataset{
		Hash:     id.Hash,
		Metadata: meta,
		Bars: map[string][]market.OHLCV{
			"600000.SH": {dailyBar("600000.SH", calendar[0], 10), dailyBar("600000.SH", calendar[1], 11)},
			"600001.SH": {dailyBar("600001.SH", calendar[0], 20), dailyBar("600001.SH", calendar[1], 21)},
		},
		Digest: "feedfacefeedface",
	}

	export, err := BuildExport(ds, exportFormatJSON)
	require.NoError(t, err)
	require.Equal(t, id.Hash, export.Package.DatasetHash, "导出身份 = 统一身份，不另算一套")

	// 导出 → 导入：从包内回显重建身份，hash 必须相同（导入侧不做第二套口径）。
	imported, err := export.Package.Metadata.Identity(calendar, IdentitySampling{Rows: 4, Symbols: 2})
	require.NoError(t, err)
	require.Equal(t, id.Hash, imported.Hash)

	// 同一请求两次导出逐字节一致（幂等：身份没变就不该产生第二份包）。
	again, err := BuildExport(ds, exportFormatJSON)
	require.NoError(t, err)
	require.Equal(t, export.Digest, again.Digest)
	require.Equal(t, export.Package.ExportID, again.Package.ExportID)

	// 生产反写研发：显式拒绝，且不碰目标端。
	sink := &fakeSink{}
	promoter, err := NewPromoter(PromoterOptions{Sink: sink})
	require.NoError(t, err)
	_, err = promoter.Promote(ctx, PromotionRequest{
		Source:    id,
		Target:    promotionTarget(),
		Direction: PromoteProductionToResearch,
		Operator:  "data-ops",
	})
	require.ErrorIs(t, err, ErrPromotionDirection)
	require.Zero(t, sink.writes)
	require.Empty(t, sink.content(promotionTarget()), "反向调用不得产出任何东西")

	// 两侧 hash 不一致：阻断且不留下内容。
	tampered := &fakeSink{readBack: "6864c3dc0e09e56064746930c98f1dcbbea0bf6e3af72388c9e0804bd4574cda"}
	tamperedPromoter, err := NewPromoter(PromoterOptions{Sink: tampered})
	require.NoError(t, err)
	record, err := tamperedPromoter.Promote(ctx, promotionRequest(id))
	require.ErrorIs(t, err, ErrIdentityMismatch)
	require.Equal(t, PromotionFailed, record.Result)
	require.Empty(t, tampered.content(promotionTarget()), "不一致时目标分区必须被回滚清空")
	t.Logf("E-V21-1 双向：export_id=%s dataset_hash=%s 反向=%v 不一致=%v",
		export.Package.ExportID, export.Package.DatasetHash, ErrPromotionDirection, record.Result)
}
