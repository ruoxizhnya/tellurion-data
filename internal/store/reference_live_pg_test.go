package store_test

// 退市腿的真源 + 真写面端到端（默认 skip）。
//
// 跑法：
//
//	$env:TUSHARE_ONLINE="1"; $env:TUSHARE_TOKEN="<token>"; $env:DATABASE_URL="postgres://.../tellurion?sslmode=disable"
//	go test ./internal/store -run TestReferenceRunner_LiveDelistedStocks -v
//
// 它证明的是 `DATA-REFDATA-JOB-WRITE` 退市腿的四件事，全部走**正常作业路径**
// （`sync.ReferenceRunner` → tushare → `ReferenceWriter`），不手写 SQL 改数：
//   - 上游 `stock_basic` 的 D 段可达，作业参数 `list_status=D` 不被缺省 L 吞掉；
//   - D 行的 `delist_date` 真的写进表，`status` 归一成 `delisted`；
//   - 同一次 D 作业**不碰在市票**（active 行数前后不变，无一行被误标退市）；
//   - 重跑幂等（总行数不翻倍）。
//
// 写面隔离在临时 schema（`scratchSchema`），**不写部署库 `market.*`**。
// 把 D 段真正灌进部署库是另一次运维动作（需授权），不是本测试的职责。

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/store"
	syncjob "tellurion-data/internal/sync"
	"tellurion-data/internal/transport/tushare"
)

func TestReferenceRunner_LiveDelistedStocks(t *testing.T) {
	if os.Getenv("TUSHARE_ONLINE") != "1" {
		t.Skip("set TUSHARE_ONLINE=1 to hit api.tushare.pro")
	}
	token := strings.TrimSpace(os.Getenv("TUSHARE_TOKEN"))
	if token == "" {
		t.Skip("TUSHARE_TOKEN is required")
	}

	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	writer, err := store.NewReferenceWriter(store.PoolWriteDB(pool), store.Options{MarketSchema: scratch})
	require.NoError(t, err)

	runner := &syncjob.ReferenceRunner{
		Transport: tushare.NewDefault(token),
		Writer:    writer,
		// "现在"用真实时钟：D 段的退市日必须早于今天才会被归一成 delisted。
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	countWhere := func(where string) int {
		var n int
		require.NoError(t, pool.QueryRow(ctx,
			"SELECT count(*) FROM "+scratch+".stocks WHERE "+where).Scan(&n))
		return n
	}

	// 1) L 段：真实在市清单入库，作为「在市票」基线。
	listed, err := runner.Execute(ctx, syncjob.Job{JobType: syncjob.JobTypeStocks})
	require.NoError(t, err)
	require.Greater(t, listed.Persisted, 4000, "listed stocks look truncated")
	assert.Equal(t, listed.Fetched, listed.Persisted)
	activeBefore := countWhere("status = 'active'")
	assert.Equal(t, listed.Persisted, activeBefore, "every listed row must land as active")
	assert.Zero(t, countWhere("status = 'delisted'"), "L 段不该产出 delisted 行")

	// 2) D 段：显式 list_status=D 走作业路径。
	delisted, err := runner.Execute(ctx, syncjob.Job{
		JobType: syncjob.JobTypeStocks,
		Params:  map[string]any{"list_status": "D"},
	})
	require.NoError(t, err)
	require.Greater(t, delisted.Fetched, 0, "上游 D 段为空 = 无法验证退市识别")
	assert.Equal(t, delisted.Fetched, delisted.Persisted)
	assert.Equal(t, delisted.Fetched, countWhere("status = 'delisted'"))
	assert.Zero(t, countWhere("status = 'delisted' AND delist_date IS NULL"),
		"每一行 delisted 都必须带 delist_date")

	// 3) 在市票没有被 D 段误标：active 行数前后一致。
	assert.Equal(t, activeBefore, countWhere("status = 'active'"),
		"D 段不得把在市票改成别的状态")

	// 4) 重跑幂等：总行数不变、delisted 行数不变。
	totalBefore := countWhere("TRUE")
	_, err = runner.Execute(ctx, syncjob.Job{
		JobType: syncjob.JobTypeStocks,
		Params:  map[string]any{"list_status": "D"},
	})
	require.NoError(t, err)
	assert.Equal(t, totalBefore, countWhere("TRUE"), "D 段重跑必须幂等，不许追加重复行")
	assert.Equal(t, delisted.Fetched, countWhere("status = 'delisted'"))

	// 留一条可复核的样本在日志里（报告引用它）。
	var sampleSymbol string
	var sampleDate time.Time
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT symbol, delist_date FROM "+scratch+".stocks WHERE status = 'delisted' ORDER BY delist_date DESC LIMIT 1").
		Scan(&sampleSymbol, &sampleDate))
	t.Logf("D 段 %d 行；样本 %s delist_date=%s", delisted.Fetched, sampleSymbol, sampleDate.Format("2006-01-02"))
}

// 历史指数成分回填的真源 + 真写面端到端（默认 skip）。
//
// 跑法：
//
//	$env:TUSHARE_ONLINE="1"; $env:TUSHARE_TOKEN="<token>"; $env:DATABASE_URL="postgres://.../tellurion?sslmode=disable"
//	go test ./internal/store -run TestReferenceRunner_LiveIndexConstituentHistory -v
//
// 它证明三件事，全部走正常作业路径（tushare → 差分 → ReferenceWriter）：
//   - 给定月末日期，库内 as_of 解析出的成分与 Tushare 原始快照**逐条**相等
//     （symbol 集合 + 权重）；
//   - 跨月调出/调入体现在 `in_date` / `out_date` 上（6 月调仓期必变动）；
//   - 重跑幂等（区间行数不翻倍）。
//
// 写面隔离在临时 schema，不写部署库 `market.*`。
func TestReferenceRunner_LiveIndexConstituentHistory(t *testing.T) {
	if os.Getenv("TUSHARE_ONLINE") != "1" {
		t.Skip("set TUSHARE_ONLINE=1 to hit api.tushare.pro")
	}
	token := strings.TrimSpace(os.Getenv("TUSHARE_TOKEN"))
	if token == "" {
		t.Skip("TUSHARE_TOKEN is required")
	}

	pool := pgPool(t)
	scratch := scratchSchema(t, pool)
	writer, err := store.NewReferenceWriter(store.PoolWriteDB(pool), store.Options{MarketSchema: scratch})
	require.NoError(t, err)
	client := tushare.NewDefault(token)
	runner := &syncjob.ReferenceRunner{Transport: client, Writer: writer}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	const indexCode = "000300.SH"
	params := map[string]any{
		"index_code": indexCode,
		"start_date": "2021-01-01",
		"end_date":   "2021-06-30",
	}
	res, err := runner.Execute(ctx, syncjob.Job{
		JobType: syncjob.JobTypeIndexConstituentsHistory,
		Params:  params,
	})
	require.NoError(t, err)
	require.Greater(t, res.Persisted, 300, "回填结果应远多于单期 300 行（含调出区间）")
	assert.Equal(t, res.Fetched, res.Persisted)

	asOf := time.Date(2021, 6, 30, 0, 0, 0, 0, time.UTC)
	stored := map[string]float64{}
	rows, err := pool.Query(ctx, "SELECT symbol, COALESCE(weight, 0) FROM "+scratch+`.index_constituents
		WHERE index_code = $1 AND in_date <= $2 AND (out_date IS NULL OR out_date > $2)`,
		indexCode, asOf)
	require.NoError(t, err)
	for rows.Next() {
		var symbol string
		var weight float64
		require.NoError(t, rows.Scan(&symbol, &weight))
		stored[symbol] = weight
	}
	require.NoError(t, rows.Err())
	rows.Close()

	raw, err := client.FetchIndexConstituents(ctx, indexCode, asOf, asOf)
	require.NoError(t, err)
	require.NotEmpty(t, raw.Rows)

	rawSymbols := make(map[string]*float64, len(raw.Rows))
	for _, row := range raw.Rows {
		rawSymbols[row.Symbol] = row.Weight
	}
	assert.Equal(t, len(rawSymbols), len(stored),
		"as_of %s 的成分条数必须与 Tushare 原始快照一致", asOf.Format("2006-01-02"))
	for symbol, rawWeight := range rawSymbols {
		storedWeight, ok := stored[symbol]
		if !assert.True(t, ok, "%s 在 Tushare 快照内但库内解析缺失", symbol) {
			continue
		}
		if rawWeight != nil {
			assert.InDelta(t, *rawWeight, storedWeight, 1e-9, "%s 权重与 Tushare 原值不一致", symbol)
		}
	}

	// 跨月变动：6 月调仓期至少一进一出，边界必须落在快照日上。
	var entered, exited int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FILTER (WHERE in_date = $2), count(*) FILTER (WHERE out_date = $2) FROM "+
			scratch+".index_constituents WHERE index_code = $1", indexCode, asOf).
		Scan(&entered, &exited))
	assert.Greater(t, entered, 0, "6 月末应有新进入的区间（in_date = 快照日）")
	assert.Greater(t, exited, 0, "6 月末应有被调出的区间（out_date = 快照日）")

	// 最早区间不得早于回填窗口内第一期快照（不把「未知」写成「2021-01-01」）。
	var earliest time.Time
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT min(in_date) FROM "+scratch+".index_constituents WHERE index_code = $1", indexCode).Scan(&earliest))
	assert.Equal(t, "2021-01-29", earliest.Format("2006-01-02"))

	// 重跑幂等：区间行数不变。
	var before int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM "+scratch+".index_constituents WHERE index_code = $1", indexCode).Scan(&before))
	_, err = runner.Execute(ctx, syncjob.Job{
		JobType: syncjob.JobTypeIndexConstituentsHistory,
		Params:  params,
	})
	require.NoError(t, err)
	var after int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM "+scratch+".index_constituents WHERE index_code = $1", indexCode).Scan(&after))
	assert.Equal(t, before, after, "重跑必须幂等，不许追加重复区间")
	t.Logf("回填 %s 2021-01..2021-06：区间 %d 行；as_of 2021-06-30 成分 %d；6 月末进 %d / 出 %d",
		indexCode, before, len(stored), entered, exited)
}
