package tushare

// 指数成分/权重腿（`index_weight`）。参考数据同步的第三条腿（DATA-INDEX-CONSTITUENTS）。
//
// 口径：`index_weight` 是**月频快照**——每期在月末交易日发布一整张「指数 →
// 成分 + 权重」表，不给成分的进出日期。本文件提供两种取法：
//   - `FetchIndexConstituents`：只要窗口内**最新一期**（常规同步用）；
//   - `FetchIndexWeightSnapshots`：要窗口内**全部期**（历史回填用，靠相邻两期
//     差分推导 `in_date/out_date`）。
//
// 两种取法的 `in_date` 都 = 该期快照日（「我们能在这一天确认它在成分内」），
// `out_date` 由写面按差分结果补，传输层不猜。

import (
	"context"
	"sort"
	"strings"
	"time"

	"tellurion-data/internal/ingest"
)

// indexWeightRowCap 是单次 `index_weight` 请求的实测行数上限。
//
// 2026-11-30 实测：一次请求 `000300.SH` 的 2021-01-01..2026-11-30 只回最近
// 24 期共 7000 行（其余被截断）。因此历史取数必须按自然月分片；本常量只用于
// 「意外打满上限」的 fail-loud，不参与分片。
const indexWeightRowCap = 7000

// FetchIndexConstituents 取指数在 [start, end] 内**最新一期**的成分与权重。
//
// 零值日期 = 不传该参数（由调用方决定窗口；本层不替它编默认窗口）。
// 空响应是**数据质量失败**而不是合法的 0 行：指数代码写错、无该接口权限时
// Tushare 都返回空集，静默写 0 行会让作业显示成功而票池永远为空。
//
// 权重按「可缺失」归一（ADR-0015）：源端没给（缺列 / 空单元格 / 无法解析）
// ⇒ `Weight == nil`（本仓不替源端编 0）；源端给出数值（含 0、负值、NaN/±Inf）
// ⇒ 原样下传，由写面拒收并报明原因——静默折成 NULL 会把「源端给了 0」或
// 「源端给了脏值」这两个事实抹掉（那是本轮一直在杀的「边界静默改写」）。
func (c *Client) FetchIndexConstituents(ctx context.Context, indexCode string, start, end time.Time) (ingest.IndexWeightSnapshot, error) {
	resp, err := c.fetchIndexWeightWindow(ctx, indexCode, start, end)
	if err != nil {
		return ingest.IndexWeightSnapshot{}, err
	}
	if len(resp.Data.Items) == 0 {
		return ingest.IndexWeightSnapshot{}, dataQuality("index_weight 对 %q 在 %s..%s 返回 0 行（代码错误或无该接口权限）",
			indexCode, formatDay(start), formatDay(end))
	}

	rows, skipped := normalizeIndexWeightRows(resp)
	if len(rows) == 0 {
		return ingest.IndexWeightSnapshot{}, dataQuality("index_weight 返回 %d 行但一行都没能归一（跳过 %d 行）",
			len(resp.Data.Items), skipped)
	}
	return latestSnapshot(rows), nil
}

// FetchIndexWeightSnapshots 取指数在 [start, end] 内**全部**月末快照，按快照日升序。
//
// 按月分片请求：单次上限约 7000 行，`000852.SH` 单期就是 1000 行，按年一次
// 会被静默截断（截断后只剩最近 24 期，回填会凭空少几年数据）。
//
// 空月规则：**已结束且被完整覆盖**的自然月返回 0 行 = 数据质量失败（源端应
// 每月发布一期）；首尾被窗口裁掉的半月、以及尚未结束的当月允许为空——前者
// 是调用方给的区间不含该期快照日，后者是月末快照还没发布。
func (c *Client) FetchIndexWeightSnapshots(ctx context.Context, indexCode string, start, end time.Time) ([]ingest.IndexWeightSnapshot, error) {
	if strings.TrimSpace(indexCode) == "" {
		return nil, invalidInput("index_weight: index_code is required")
	}
	if start.IsZero() || end.IsZero() {
		return nil, invalidInput("index_weight 历史回填需要显式 start/end（不替调用方编窗口）")
	}
	if end.Before(start) {
		return nil, invalidInput("index_weight: end %s is before start %s", formatDay(end), formatDay(start))
	}

	windows := monthWindows(start, end)
	byDate := make(map[string]*ingest.IndexWeightSnapshot, len(windows))
	order := make([]string, 0, len(windows))
	today := c.today()

	for _, w := range windows {
		resp, err := c.fetchIndexWeightWindow(ctx, indexCode, w.start, w.end)
		if err != nil {
			return nil, err
		}
		if len(resp.Data.Items) >= indexWeightRowCap {
			return nil, dataQuality("index_weight 对 %q 在 %s..%s 返回 %d 行，打满单次上限（疑似截断）",
				indexCode, formatDay(w.start), formatDay(w.end), len(resp.Data.Items))
		}

		rows, _ := normalizeIndexWeightRows(resp)
		if len(rows) == 0 {
			if w.fullMonth() && w.end.Before(today) {
				return nil, dataQuality("index_weight 对 %q 在 %s..%s 返回 0 行（该自然月应有月末快照）",
					indexCode, formatDay(w.start), formatDay(w.end))
			}
			continue
		}

		for _, row := range rows {
			key := row.InDate.Format("20060102")
			snap, ok := byDate[key]
			if !ok {
				snap = &ingest.IndexWeightSnapshot{TradeDate: row.InDate}
				byDate[key] = snap
				order = append(order, key)
			}
			snap.Rows = append(snap.Rows, ingest.IndexWeightRow{Symbol: row.Symbol, Weight: row.Weight})
		}
	}

	if len(order) == 0 {
		return nil, dataQuality("index_weight 对 %q 在 %s..%s 没有任何快照",
			indexCode, formatDay(start), formatDay(end))
	}
	sort.Strings(order)

	out := make([]ingest.IndexWeightSnapshot, 0, len(order))
	for _, key := range order {
		out = append(out, dedupeSnapshot(*byDate[key]))
	}
	return out, nil
}

// fetchIndexWeightWindow 发一次 `index_weight` 请求（不分片，窗口由调用方保证）。
func (c *Client) fetchIndexWeightWindow(ctx context.Context, indexCode string, start, end time.Time) (*response, error) {
	params := map[string]interface{}{"index_code": indexCode}
	if !start.IsZero() {
		params["start_date"] = start.Format("20060102")
	}
	if !end.IsZero() {
		params["end_date"] = end.Format("20060102")
	}
	resp, err := c.call(ctx, "index_weight", params, "index_code,con_code,trade_date,weight")
	if err != nil {
		return nil, err
	}
	// 契约：`con_code` / `trade_date` 是语义必需列；`index_code` / `weight`
	// 缺列时分别回落到入参与 **nil**（权重为空是源端允许的，见 ADR-0015：
	// 「没给权重」必须与「权重是 0」分开，谁来都不许把它折成 0）。
	if err := requireFields(resp, "con_code", "trade_date"); err != nil {
		return nil, err
	}
	return resp, nil
}

// normalizeIndexWeightRows 把整张响应归一成行（不做「只留最新一期」的截取）。
//
// 列为空/日期不可解析的行计入 skipped（不静默当成「该期没有这只票」）；
// 权重缺失不跳过整行——成分名单本身是事实，缺的只是权重。响应里的
// `index_code` 列不回填到行上：写面按**入参指数**落库，源端回显不参与归属
// （回显被别人拼错时不至于把行写到别的指数下）。
func normalizeIndexWeightRows(resp *response) ([]ingest.ConstituentInterval, int) {
	conIdx := columnIndex(resp, "con_code")
	dateIdx := columnIndex(resp, "trade_date")
	weightIdx := columnIndex(resp, "weight")
	if conIdx < 0 || dateIdx < 0 {
		return nil, len(resp.Data.Items)
	}

	out := make([]ingest.ConstituentInterval, 0, len(resp.Data.Items))
	skipped := 0
	for _, item := range resp.Data.Items {
		d, err := time.Parse("20060102", tushareCell(item, dateIdx))
		if err != nil {
			skipped++
			continue
		}
		symbol := tushareCell(item, conIdx)
		if symbol == "" {
			skipped++
			continue
		}
		out = append(out, ingest.ConstituentInterval{
			Symbol: symbol,
			InDate: d,
			Weight: indexWeightPtr(item, weightIdx),
		})
	}
	return out, skipped
}

// indexWeightPtr 归一 `weight` 单元格，只区分「有没有值」与「值是什么」：
//
//	缺列 / 空单元格 / 不可解析（N/A、--、13,42）⇒ nil（源端没披露）
//	NaN / ±Inf                                  ⇒ 原样下传（源端脏值）
//	有限数值                                     ⇒ 原值（含 0 / 负值，交给写面判）
//
// 非有限不能折成 `nil`：那会把「源端给了 NaN」改写成「未披露」，下游再也分不开
// （ADR-0015）。写面对非有限值是拒收 + 说明是哪一行，所以这里必须让它活着到写面。
func indexWeightPtr(item []any, idx int) *float64 {
	f, ok := tushareFloatRaw(item, idx)
	if !ok {
		return nil
	}
	return &f
}

// latestSnapshot 只留 `in_date` 最大的一期，装成快照形状。
func latestSnapshot(rows []ingest.ConstituentInterval) ingest.IndexWeightSnapshot {
	var latest time.Time
	for _, row := range rows {
		if row.InDate.After(latest) {
			latest = row.InDate
		}
	}
	snap := ingest.IndexWeightSnapshot{TradeDate: latest, Rows: make([]ingest.IndexWeightRow, 0, len(rows))}
	for _, row := range rows {
		if row.InDate.Equal(latest) {
			snap.Rows = append(snap.Rows, ingest.IndexWeightRow{Symbol: row.Symbol, Weight: row.Weight})
		}
	}
	return dedupeSnapshot(snap)
}

// dedupeSnapshot 按 symbol 去重（同一期重复出现时后到者覆盖权重）。
//
// 表上没有唯一键，重复行落库会让读面把同一只票算两次；源端目前不重复，
// 这里只是防线。
func dedupeSnapshot(snap ingest.IndexWeightSnapshot) ingest.IndexWeightSnapshot {
	seen := make(map[string]int, len(snap.Rows))
	rows := make([]ingest.IndexWeightRow, 0, len(snap.Rows))
	for _, row := range snap.Rows {
		if at, ok := seen[row.Symbol]; ok {
			rows[at] = row
			continue
		}
		seen[row.Symbol] = len(rows)
		rows = append(rows, row)
	}
	return ingest.IndexWeightSnapshot{TradeDate: snap.TradeDate, Rows: rows}
}

// monthWindow 是一个自然月窗口（首尾月按调用方区间裁剪）。
type monthWindow struct {
	start time.Time
	end   time.Time
}

// monthWindows 把 [start, end] 切成自然月窗口，升序。
func monthWindows(start, end time.Time) []monthWindow {
	start = utcDay(start)
	end = utcDay(end)
	out := make([]monthWindow, 0, 12)
	for cursor := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC); !cursor.After(end); cursor = cursor.AddDate(0, 1, 0) {
		w := monthWindow{
			start: cursor,
			end:   time.Date(cursor.Year(), cursor.Month()+1, 0, 0, 0, 0, 0, time.UTC),
		}
		if w.start.Before(start) {
			w.start = start
		}
		if w.end.After(end) {
			w.end = end
		}
		out = append(out, w)
	}
	return out
}

// fullMonth 判断窗口是否覆盖整个自然月（首尾被裁剪的月返回 false）。
func (w monthWindow) fullMonth() bool {
	return w.start.Day() == 1 &&
		w.end.Equal(time.Date(w.end.Year(), w.end.Month()+1, 0, 0, 0, 0, 0, time.UTC))
}

// today 返回客户端时钟的 UTC 自然日。
func (c *Client) today() time.Time { return utcDay(c.now()) }

// utcDay 把时刻截到 UTC 零点（与库里 DATE 列口径一致）。
func utcDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// formatDay 只服务于错误文案：零值日期写「不限」而不是 0001-01-01。
func formatDay(d time.Time) string {
	if d.IsZero() {
		return "不限"
	}
	return d.Format("2006-01-02")
}
