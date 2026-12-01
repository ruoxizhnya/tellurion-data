package tushare

// 历史快照取数（按月分片）的 fixture 测试：不依赖配额，钉住分片窗口、
// 快照分组/排序、同票去重、空月规则与「打满单次上限」的 fail-loud。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// snapshotServer 起一个按「请求月」回数据的假网关。
func snapshotServer(t *testing.T, byMonth map[string][][]any) (*Client, *[]map[string]any) {
	t.Helper()

	calls := make([]map[string]any, 0, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		params := req.Params
		calls = append(calls, params)
		start, _ := params["start_date"].(string)
		month := ""
		if len(start) >= 6 {
			month = start[:6]
		}
		items := byMonth[month]
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"msg":  "",
			"data": map[string]any{
				"fields": []string{"index_code", "con_code", "trade_date", "weight"},
				"items":  items,
			},
		})
	}))
	t.Cleanup(srv.Close)

	c := New(Config{
		Token:   "test-token",
		BaseURL: srv.URL,
		Now:     func() time.Time { return time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC) },
	})
	return c, &calls
}

// 两个自然月各一次请求；快照按期分组并按日升序；同票重复行后到者覆盖。
func TestFetchIndexWeightSnapshots_GroupsMonthlySnapshots(t *testing.T) {
	c, calls := snapshotServer(t, map[string][][]any{
		"202101": {
			{"000300.SH", "600519.SH", "20210129", 3.1},
			{"000300.SH", "000001.SZ", "20210129", 1.0},
			{"000300.SH", "600519.SH", "20210129", 3.15}, // 重复行
		},
		"202102": {
			{"000300.SH", "600519.SH", "20210226", 3.2},
			{"000300.SH", "600000.SH", "20210226", 2.0},
		},
	})

	start := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2021, 2, 28, 0, 0, 0, 0, time.UTC)
	snaps, err := c.FetchIndexWeightSnapshots(context.Background(), "000300.SH", start, end)
	if err != nil {
		t.Fatalf("FetchIndexWeightSnapshots: %v", err)
	}
	if len(*calls) != 2 {
		t.Fatalf("requests = %d, want one per natural month", len(*calls))
	}
	if (*calls)[0]["start_date"] != "20210101" || (*calls)[0]["end_date"] != "20210131" {
		t.Fatalf("january window = %v..%v", (*calls)[0]["start_date"], (*calls)[0]["end_date"])
	}
	if len(snaps) != 2 {
		t.Fatalf("snapshots = %d, want 2", len(snaps))
	}
	if snaps[0].TradeDate.Format("20060102") != "20210129" || snaps[1].TradeDate.Format("20060102") != "20210226" {
		t.Fatalf("snapshot order = %s, %s", snaps[0].TradeDate, snaps[1].TradeDate)
	}
	if len(snaps[0].Rows) != 2 {
		t.Fatalf("january rows = %d, want 2 after dedupe: %+v", len(snaps[0].Rows), snaps[0].Rows)
	}
	if snaps[0].Rows[0].Symbol != "600519.SH" || snaps[0].Rows[0].Weight == nil || *snaps[0].Rows[0].Weight != 3.15 {
		t.Fatalf("dedupe must keep the last row: %+v", snaps[0].Rows[0])
	}
	for _, row := range snaps[0].Rows {
		if row.Symbol == "" {
			t.Fatalf("row symbol is empty: %+v", row)
		}
	}
}

// 已结束的完整自然月 0 行 = 数据质量失败（源端应发布月度快照）。
func TestFetchIndexWeightSnapshots_EmptyPastMonthFailsClosed(t *testing.T) {
	c, _ := snapshotServer(t, map[string][][]any{
		"202101": {{"000300.SH", "600519.SH", "20210129", 3.1}},
	})

	start := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2021, 2, 28, 0, 0, 0, 0, time.UTC)
	if _, err := c.FetchIndexWeightSnapshots(context.Background(), "000300.SH", start, end); err == nil {
		t.Fatal("empty february (past, full month) must be an error")
	}
}

// 当月（尚未结束/月末快照未发布）为空是合法的：只回已有的期。
func TestFetchIndexWeightSnapshots_AllowsEmptyCurrentMonth(t *testing.T) {
	c, _ := snapshotServer(t, map[string][][]any{
		"202610": {{"000300.SH", "600519.SH", "20261030", 3.1}},
	})

	start := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC) // 2026-11 未结束（Now 同日）
	snaps, err := c.FetchIndexWeightSnapshots(context.Background(), "000300.SH", start, end)
	if err != nil {
		t.Fatalf("FetchIndexWeightSnapshots: %v", err)
	}
	if len(snaps) != 1 || snaps[0].TradeDate.Format("20060102") != "20261030" {
		t.Fatalf("snapshots = %+v", snaps)
	}
}

// 单次请求打满 7000 行 = 疑似截断，必须响亮失败而不是少几年数据。
func TestFetchIndexWeightSnapshots_RowCapFailsClosed(t *testing.T) {
	items := make([][]any, 0, indexWeightRowCap)
	for i := 0; i < indexWeightRowCap; i++ {
		items = append(items, []any{"000300.SH", "600519.SH", "20210129", 1.0})
	}
	c, _ := snapshotServer(t, map[string][][]any{"202101": items})

	start := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2021, 1, 31, 0, 0, 0, 0, time.UTC)
	if _, err := c.FetchIndexWeightSnapshots(context.Background(), "000300.SH", start, end); err == nil {
		t.Fatal("response hitting the row cap must be an error")
	}
}

// 脏行（坏日期 / 空代码）跳过且不污染快照；源端回显的 index_code 不参与归属
// （写面按入参指数落库，回显为空也不该让整行失效）。
func TestFetchIndexWeightSnapshots_SkipsMalformedRows(t *testing.T) {
	c, _ := snapshotServer(t, map[string][][]any{
		"202101": {
			{"", "600519.SH", "20210129", 3.1},   // index_code 回显空 ⇒ 行仍有效
			{"000300.SH", "", "20210129", 1.0},   // con_code 空 ⇒ 跳过
			{"000300.SH", "000001.SZ", "bad", 1}, // 日期坏 ⇒ 跳过
			{"000300.SH", "600000.SH", "20210129", 2.0},
		},
	})

	start := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2021, 1, 31, 0, 0, 0, 0, time.UTC)
	snaps, err := c.FetchIndexWeightSnapshots(context.Background(), "000300.SH", start, end)
	if err != nil {
		t.Fatalf("FetchIndexWeightSnapshots: %v", err)
	}
	if len(snaps) != 1 || len(snaps[0].Rows) != 2 {
		t.Fatalf("snapshots = %+v, want 1 snapshot with 2 valid rows", snaps)
	}
	if snaps[0].Rows[0].Symbol != "600519.SH" || snaps[0].Rows[1].Symbol != "600000.SH" {
		t.Fatalf("valid symbols = %+v, want 600519.SH then 600000.SH", snaps[0].Rows)
	}
}

// monthWindows：首尾裁剪 + 完整月判定。
func TestMonthWindowsClipsEdges(t *testing.T) {
	start := time.Date(2021, 1, 15, 0, 0, 0, 0, time.UTC)
	end := time.Date(2021, 3, 10, 0, 0, 0, 0, time.UTC)
	windows := monthWindows(start, end)
	if len(windows) != 3 {
		t.Fatalf("windows = %d, want 3", len(windows))
	}
	if windows[0].start.Format("2006-01-02") != "2021-01-15" || windows[0].fullMonth() {
		t.Fatalf("first window = %+v, want clipped january", windows[0])
	}
	if windows[1].start.Format("2006-01-02") != "2021-02-01" ||
		windows[1].end.Format("2006-01-02") != "2021-02-28" || !windows[1].fullMonth() {
		t.Fatalf("middle window = %+v, want full february", windows[1])
	}
	if windows[2].end.Format("2006-01-02") != "2021-03-10" || windows[2].fullMonth() {
		t.Fatalf("last window = %+v, want clipped march", windows[2])
	}
}
