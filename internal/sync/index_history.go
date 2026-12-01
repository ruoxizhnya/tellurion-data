package syncjob

// 历史指数成分回填（`index_constituents_history`）。
//
// 目标：把 `index_weight` 的月频快照序列变成 `market.index_constituents` 的
// 时点区间，让读面能按 `as_of` 还原「某个历史日期当时是谁在成分内」。
//
// 差分口径（唯一的真相来源）：
//   - `in_date` = **首次观测到**该票在某期快照内 的期日；
//   - `out_date` = **首次观测到**它不在快照内 的下一期期日；
//   - 最后一期仍在成分内的票 `out_date = NULL`（当前成分）；
//   - `weight` = 该区间内最后一次非空观测值（区间只保留一个权重，不拆段）。
//
// 局限必须说清：源端是月频快照，月内的进出看不到；区间边界是「观测日」而
// 不是真实生效日。因此本表可以支撑月级 PIT 回测，但不能回答「某月 15 日
// 是否已在成分内」。写面与读面的口径见 `docs/db-schema.md` §9.6。

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"tellurion-data/internal/ingest"
)

// syncIndexConstituentsHistory 取 [start, end] 内全部月末快照，差分后整段替换。
//
// 参数全部必填：`index_code`、`start_date` / `end_date`。不替调用方编窗口——
// 回填区间直接决定「哪一段历史有区间数据」，默认值会让一次误触发写满整表。
func (r *ReferenceRunner) syncIndexConstituentsHistory(ctx context.Context, job Job) (ingest.ProcessResult, error) {
	indexCode := strings.TrimSpace(stringField(job.Params, "index_code"))
	if indexCode == "" {
		return ingest.ProcessResult{}, fmt.Errorf("%w: index_code is required", ErrInvalidParams)
	}
	start, err := dateField(job.Params, "start_date")
	if err != nil {
		return ingest.ProcessResult{}, err
	}
	end, err := dateField(job.Params, "end_date")
	if err != nil {
		return ingest.ProcessResult{}, err
	}
	if start.IsZero() || end.IsZero() {
		return ingest.ProcessResult{}, fmt.Errorf("%w: start_date and end_date are required for index constituent history", ErrInvalidParams)
	}
	if end.Before(start) {
		return ingest.ProcessResult{}, fmt.Errorf("%w: end_date %s is before start_date %s",
			ErrInvalidParams, end.Format("2006-01-02"), start.Format("2006-01-02"))
	}

	snapshots, err := r.Transport.FetchIndexWeightSnapshots(ctx, indexCode, start, end)
	if err != nil {
		return ingest.ProcessResult{}, fmt.Errorf("reference index constituents history: fetch: %w", err)
	}
	rows, err := DeriveIndexConstituentIntervals(indexCode, snapshots)
	if err != nil {
		return ingest.ProcessResult{}, fmt.Errorf("reference index constituents history: derive: %w", err)
	}
	written, err := r.Writer.ReplaceIndexConstituentHistory(ctx, indexCode, rows)
	if err != nil {
		return ingest.ProcessResult{}, fmt.Errorf("reference index constituents history: persist: %w", err)
	}
	return ingest.ProcessResult{
		DataType:  job.JobType,
		Source:    r.source(),
		Fetched:   len(rows),
		Persisted: written,
	}, nil
}

// DeriveIndexConstituentIntervals 把按期快照差分成 `in_date/out_date` 区间。
//
// 输入必须按期日严格升序（乱序/重复期日直接拒——重复期日会让同一天既当
// `in_date` 又当 `out_date`，区间语义崩掉）。输出按 (in_date, symbol, out_date)
// 排序，保证同输入同输出（便于对拍与幂等重跑）。
//
// 权重按「可缺失」处理（ADR-0015）：某一期 `Weight == nil` = 源端本期未披露，
// **不覆盖**已观测到的权重；`&0` 是源端明确给出的 0，原样保留交给写面拒收
// （写面不接受 0 权重，见 `store.ReplaceIndexConstituentHistory`）。
func DeriveIndexConstituentIntervals(indexCode string, snapshots []ingest.IndexWeightSnapshot) ([]ingest.ConstituentInterval, error) {
	indexCode = strings.TrimSpace(indexCode)
	if indexCode == "" {
		return nil, fmt.Errorf("index constituent history: index_code is required")
	}
	if len(snapshots) == 0 {
		return nil, fmt.Errorf("index constituent history: %s: no snapshots", indexCode)
	}

	sorted := make([]ingest.IndexWeightSnapshot, len(snapshots))
	copy(sorted, snapshots)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].TradeDate.Before(sorted[j].TradeDate) })
	for i, snap := range sorted {
		if snap.TradeDate.IsZero() {
			return nil, fmt.Errorf("index constituent history: %s: snapshot %d has zero trade_date", indexCode, i)
		}
		if i > 0 && !snap.TradeDate.After(sorted[i-1].TradeDate) {
			return nil, fmt.Errorf("index constituent history: %s: duplicate snapshot date %s",
				indexCode, snap.TradeDate.Format("2006-01-02"))
		}
		if len(snap.Rows) == 0 {
			return nil, fmt.Errorf("index constituent history: %s: snapshot %s has no rows",
				indexCode, snap.TradeDate.Format("2006-01-02"))
		}
	}

	open := make(map[string]*ingest.ConstituentInterval, len(sorted[0].Rows))
	closed := make([]ingest.ConstituentInterval, 0, len(sorted[0].Rows))

	for _, snap := range sorted {
		day := snap.TradeDate
		present := make(map[string]struct{}, len(snap.Rows))
		for _, row := range snap.Rows {
			symbol := strings.TrimSpace(row.Symbol)
			if symbol == "" {
				continue
			}
			present[symbol] = struct{}{}
			if current, ok := open[symbol]; ok {
				// 本期未披露（nil）不覆盖上期观测；0 是源端明确给的值，原样带出。
				if row.Weight != nil {
					current.Weight = row.Weight
				}
				continue
			}
			open[symbol] = &ingest.ConstituentInterval{
				IndexCode: indexCode,
				Symbol:    symbol,
				InDate:    day,
				Weight:    row.Weight,
			}
		}
		for symbol, current := range open {
			if _, ok := present[symbol]; ok {
				continue
			}
			outDate := day
			current.OutDate = &outDate
			closed = append(closed, *current)
			delete(open, symbol)
		}
	}

	out := make([]ingest.ConstituentInterval, 0, len(closed)+len(open))
	out = append(out, closed...)
	for _, row := range open {
		out = append(out, *row)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("index constituent history: %s: derived no intervals", indexCode)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].InDate.Equal(out[j].InDate) {
			return out[i].InDate.Before(out[j].InDate)
		}
		if out[i].Symbol != out[j].Symbol {
			return out[i].Symbol < out[j].Symbol
		}
		return outDateLess(out[i].OutDate, out[j].OutDate)
	})
	return out, nil
}

// outDateLess 是 `OutDate` 的稳定排序判据（contracts v0.17.0 起是 `*time.Time`）。
//
// `nil` = 仍在指数内（开放区间），排在最后：开放区间在时间轴上最长，排在有调出
// 日的区间之后才能让同输入同输出。nil 与有值之间不比较大小（没有「哪个更晚」
// 的问题，只有「还没结束」）。
func outDateLess(a, b *time.Time) bool {
	switch {
	case a == nil:
		return false
	case b == nil:
		return true
	default:
		return a.Before(*b)
	}
}
