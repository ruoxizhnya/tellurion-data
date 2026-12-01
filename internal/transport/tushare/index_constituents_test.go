package tushare

// 指数成分腿的 fixture 测试（不依赖配额）：`index_weight` 的响应形状、
// 「窗口内只取最新一期」的归一规则、以及空响应/缺列必须 fail-closed。
//
// 真链路腿在 `live_test.go`（TUSHARE_ONLINE=1）；这条腿保证 CI 能跑。

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// indexWeightServer 起一个假的 tushare 网关，按给定 fields/items 回应
// `index_weight`，并把收到的请求体记下来供断言。
func indexWeightServer(t *testing.T, fields []string, items [][]any) (*Client, *map[string]any) {
	t.Helper()

	got := map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		got["api_name"] = req.APIName
		got["params"] = req.Params
		got["fields"] = req.Fields

		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"msg":  "",
			"data": map[string]any{"fields": fields, "items": items},
		})
	}))
	t.Cleanup(srv.Close)

	c := New(Config{Token: "test-token", BaseURL: srv.URL, MaxRetries: 0})
	return c, &got
}

// TestFetchIndexConstituents_KeepsLatestSnapshotOnly：窗口里同时有两期时，
// 只保留最大 trade_date；in_date = 该期快照日、out_date 留空、权重按行带出。
func TestFetchIndexConstituents_KeepsLatestSnapshotOnly(t *testing.T) {
	fields := []string{"index_code", "con_code", "trade_date", "weight"}
	items := [][]any{
		{"000300.SH", "600519.SH", "20260930", 3.1},
		{"000300.SH", "000001.SZ", "20260930", 1.0},
		{"000300.SH", "600519.SH", "20261031", 3.2},
		{"000300.SH", "000001.SZ", "20261031", 1.1},
		{"", "600000.SH", "20261031", 0.5}, // index_code 回显为空不影响归属（写面按入参落库）
	}
	c, got := indexWeightServer(t, fields, items)

	start := time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC)
	rows, err := c.FetchIndexConstituents(context.Background(), "000300.SH", start, end)
	if err != nil {
		t.Fatalf("FetchIndexConstituents: %v", err)
	}

	if (*got)["api_name"] != "index_weight" {
		t.Fatalf("api_name = %v, want index_weight", (*got)["api_name"])
	}
	params := (*got)["params"].(map[string]any)
	if params["index_code"] != "000300.SH" {
		t.Fatalf("index_code param = %v", params["index_code"])
	}
	if params["start_date"] != "20260715" || params["end_date"] != "20261112" {
		t.Fatalf("window params = %v..%v", params["start_date"], params["end_date"])
	}

	if len(rows.Rows) != 3 {
		t.Fatalf("rows = %d (%+v), want 3 rows of the 20261031 snapshot", len(rows.Rows), rows)
	}
	snapshot := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	if !rows.TradeDate.Equal(snapshot) {
		t.Fatalf("trade_date = %s, want snapshot date %s", rows.TradeDate, snapshot)
	}
	bySymbol := map[string]*float64{}
	for _, row := range rows.Rows {
		bySymbol[row.Symbol] = row.Weight
	}
	if bySymbol["600519.SH"] == nil || *bySymbol["600519.SH"] != 3.2 ||
		bySymbol["000001.SZ"] == nil || *bySymbol["000001.SZ"] != 1.1 ||
		bySymbol["600000.SH"] == nil || *bySymbol["600000.SH"] != 0.5 {
		t.Fatalf("weights = %v", bySymbol)
	}
}

// 权重缺失（缺列 / 空单元格）⇒ nil，**不是 0**：源端允许不给权重（ADR-0015），
// 传输层不许把它折成 0（那会让「没给」与「给了 0」在下游不可分）。
func TestFetchIndexConstituents_KeepsMissingWeightAsNil(t *testing.T) {
	start := time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC)

	t.Run("缺 weight 列", func(t *testing.T) {
		c, _ := indexWeightServer(t,
			[]string{"index_code", "con_code", "trade_date"},
			[][]any{{"000300.SH", "600519.SH", "20261031"}})

		snap, err := c.FetchIndexConstituents(context.Background(), "000300.SH", start, end)
		if err != nil {
			t.Fatalf("FetchIndexConstituents: %v", err)
		}
		if len(snap.Rows) != 1 || snap.Rows[0].Weight != nil {
			t.Fatalf("rows = %+v, want one row with nil weight（缺列 ≠ 0）", snap.Rows)
		}
	})

	t.Run("weight 单元格为空", func(t *testing.T) {
		c, _ := indexWeightServer(t,
			[]string{"index_code", "con_code", "trade_date", "weight"},
			[][]any{
				{"000300.SH", "600519.SH", "20261031", ""},
				{"000300.SH", "000001.SZ", "20261031", 1.1},
			})

		snap, err := c.FetchIndexConstituents(context.Background(), "000300.SH", start, end)
		if err != nil {
			t.Fatalf("FetchIndexConstituents: %v", err)
		}
		bySymbol := map[string]*float64{}
		for _, row := range snap.Rows {
			bySymbol[row.Symbol] = row.Weight
		}
		if bySymbol["600519.SH"] != nil {
			t.Fatalf("空权重 = %v, want nil（空 ≠ 0）", *bySymbol["600519.SH"])
		}
		if bySymbol["000001.SZ"] == nil || *bySymbol["000001.SZ"] != 1.1 {
			t.Fatalf("有值权重 = %v, want 1.1", bySymbol["000001.SZ"])
		}
	})

	t.Run("源端明确给出 0 原样保留", func(t *testing.T) {
		c, _ := indexWeightServer(t,
			[]string{"index_code", "con_code", "trade_date", "weight"},
			[][]any{{"000300.SH", "600519.SH", "20261031", 0}})

		snap, err := c.FetchIndexConstituents(context.Background(), "000300.SH", start, end)
		if err != nil {
			t.Fatalf("FetchIndexConstituents: %v", err)
		}
		if len(snap.Rows) != 1 || snap.Rows[0].Weight == nil || *snap.Rows[0].Weight != 0 {
			t.Fatalf("rows = %+v, want explicit 0（由写面拒收，传输层不替它折 nil）", snap.Rows)
		}
	})

	// 非有限值是**源端脏数据**，不是「未披露」：必须原样下传，让写面拒收并报出
	// 是哪一行；折成 nil 等于把「源端给了 NaN」洗成「源端没给」（ADR-0015）。
	//
	// 到达路径只能是**字符串单元格**：JSON 本身没有 NaN/Inf 字面量，但 Tushare
	// 会用字符串回填异常值，而 `strconv.ParseFloat("NaN")` / `("Infinity")` 是
	// 合法解析——这正是要挡的那条缝。
	t.Run("NaN 与 ±Inf 原样下传，不许洗成 nil", func(t *testing.T) {
		for name, bad := range map[string]string{
			"NaN":  "NaN",
			"+Inf": "Infinity",
			"-Inf": "-Infinity",
		} {
			c, _ := indexWeightServer(t,
				[]string{"index_code", "con_code", "trade_date", "weight"},
				[][]any{{"000300.SH", "600519.SH", "20261031", bad}})

			snap, err := c.FetchIndexConstituents(context.Background(), "000300.SH", start, end)
			if err != nil {
				t.Fatalf("%s: FetchIndexConstituents: %v", name, err)
			}
			if len(snap.Rows) != 1 || snap.Rows[0].Weight == nil {
				t.Fatalf("%s: rows = %+v, want 原样下传（nil 会把脏值洗成未披露）", name, snap.Rows)
			}
			got := *snap.Rows[0].Weight
			if !(math.IsNaN(got) || math.IsInf(got, 0)) {
				t.Fatalf("%s: weight = %v, want 非有限值原样保留", name, got)
			}
		}
	})
}

// TestFetchIndexConstituents_EmptyResponseFailsClosed：空集不是合法的 0 行。
// 指数代码写错与无该接口权限在 Tushare 侧都是空集；静默成功会让作业看起来
// 绿了而票池永远解析为空。
func TestFetchIndexConstituents_EmptyResponseFailsClosed(t *testing.T) {
	c, _ := indexWeightServer(t, []string{"index_code", "con_code", "trade_date", "weight"}, nil)

	_, err := c.FetchIndexConstituents(context.Background(), "000300.SH", time.Time{}, time.Time{})
	if err == nil {
		t.Fatal("empty index_weight response must be an error, got nil")
	}
}

// TestFetchIndexConstituents_MissingRequiredColumnFailsClosed：契约列缺失时
// 不能靠「全是空串」蒙混过去。
func TestFetchIndexConstituents_MissingRequiredColumnFailsClosed(t *testing.T) {
	c, _ := indexWeightServer(t, []string{"index_code", "trade_date", "weight"}, [][]any{
		{"000300.SH", "20261031", 3.2},
	})

	_, err := c.FetchIndexConstituents(context.Background(), "000300.SH", time.Time{}, time.Time{})
	if err == nil {
		t.Fatal("missing con_code column must be an error, got nil")
	}
}
