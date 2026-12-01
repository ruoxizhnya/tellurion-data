package altfeed_test

// 真库端到端验收（ADR-0016）：**只给配置**，把一个形状与 tushare 完全不同的
// 数据源接进生产链路，跑到「落库 → 兼容读面 → HTTP」。
//
// 隔离纪律（这条是硬约束）：所有行只写进**临时 schema**，跑完 `DROP SCHEMA
// ... CASCADE`；不碰 `market` / `public`，也不碰任何部署库。用例在
// `DATABASE_URL` 未设置时 skip（CI 与本地裸跑都不算失败）。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion-data/internal/assembly"
	"tellurion-data/internal/httpapi"
	"tellurion-data/internal/ingest"
	"tellurion-data/internal/schema"
	"tellurion-data/internal/serving"
	"tellurion-data/internal/sources/altfeed"
	"tellurion-data/internal/store"
	syncjob "tellurion-data/internal/sync"
)

// scratch 是本次验证的临时 schema 与配套组件。
type scratch struct {
	name   string
	pool   *pgxpool.Pool
	reader *store.Store
	writer *store.Writer
}

func newScratch(t *testing.T) *scratch {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping the real-PG leg")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	require.NoError(t, pool.Ping(context.Background()))
	t.Cleanup(pool.Close)

	ctx := context.Background()
	name := fmt.Sprintf("altfeed_accept_%d", time.Now().UnixNano())
	_, err = pool.Exec(ctx, "CREATE SCHEMA "+name)
	require.NoError(t, err)
	// 跑完删干净：这次验证不许在任何非临时位置留下行。
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+name+" CASCADE")
	})

	for _, stmt := range schema.MarketStatements() {
		if strings.HasPrefix(stmt, "CREATE SCHEMA") {
			continue
		}
		_, err := pool.Exec(ctx, strings.ReplaceAll(stmt, "market.", name+"."))
		require.NoError(t, err)
	}
	for _, stmt := range schema.VisibleAtStatements() {
		if !strings.Contains(stmt, "market.") {
			continue // public.* 那一半不属于临时 schema
		}
		_, err := pool.Exec(ctx, strings.ReplaceAll(stmt, "market.", name+"."))
		require.NoError(t, err)
	}

	opts := store.Options{MarketSchema: name}
	reader, err := store.New(store.PoolQuerier(pool), opts)
	require.NoError(t, err)
	writer, err := store.NewWriter(store.PoolWriteDB(pool), opts)
	require.NoError(t, err)
	return &scratch{name: name, pool: pool, reader: reader, writer: writer}
}

// runner 只靠「配置 + 登记」装出作业链：`sources.Register()` 那一行之后，
// 剩下的全是既有代码（挂载面 → ETL → 写面）。
func (s *scratch) runner(t *testing.T) *syncjob.Runner {
	t.Helper()
	require.NoError(t, altfeed.Register())

	cfg, err := ingest.ParseMountConfig([]string{
		"DATA_SOURCES=altfeed",
		"DATA_SOURCE_ALTFEED_ENABLED=true",
	})
	require.NoError(t, err)

	reg, err := assembly.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err)

	clock := func() time.Time { return time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC) }
	return syncjob.NewRunner(assembly.Pipeline(reg, s.writer, clock))
}

func runJob(t *testing.T, runner *syncjob.Runner, jobType string, symbols []string) (ingest.ProcessResult, error) {
	t.Helper()
	job, err := syncjob.NewJob(jobType, map[string]any{
		"symbols":    symbols,
		"start_date": "20260302",
		"end_date":   "20260306",
	}, 0)
	require.NoError(t, err)
	return runner.Execute(context.Background(), job)
}

// 主腿：拉取 → 入库 → 兼容读面 → HTTP，全程只靠配置。
func TestAcceptance_AltfeedRunsTheWholeChainWithConfigOnly(t *testing.T) {
	s := newScratch(t)
	runner := s.runner(t)

	res, err := runJob(t, runner, ingest.DataTypeOHLCDaily, []string{altfeed.SymbolFull})
	require.NoError(t, err)
	assert.Equal(t, 5, res.Fetched)
	assert.Equal(t, 5, res.Persisted, "五条合成日线必须全部落库")
	assert.Zero(t, res.Skipped)

	from := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 3, 6, 0, 0, 0, 0, time.UTC)
	bars, err := s.reader.ReadBars(context.Background(), []string{altfeed.SymbolFull}, from, to, market.Freq1d)
	require.NoError(t, err)
	require.Len(t, bars, 5)

	// 单位换算必须在模块里就完成：库里存的是**股**，不是手。
	assert.Equal(t, float64(1000)*100, bars[0].Volume)
	assert.Equal(t, float64(1001)*100, bars[1].Volume)
	assert.Equal(t, float64(7000), bars[0].Turnover, "千元 → 元")
	assert.Equal(t, 50.0, bars[0].Close, "收盘价来自源侧字符串 50.00")
	assert.False(t, bars[0].VisibleAt.IsZero(), "可见时刻必须由闸门按声明锚点填好")
	assert.Equal(t, market.Freq1d, bars[0].Frequency)
}

// 读面腿：同一条数据经 G3 兼容端点（core 的 HTTP provider 打的就是这组路由）
// 出去，形状与原源无关。
func TestAcceptance_AltfeedIsVisibleThroughTheLegacyReadFace(t *testing.T) {
	s := newScratch(t)
	runner := s.runner(t)
	_, err := runJob(t, runner, ingest.DataTypeOHLCDaily, []string{altfeed.SymbolFull})
	require.NoError(t, err)

	agg, err := serving.New(serving.Options{
		Bars:     s.reader,
		Universe: s.reader,
		Calendar: s.reader,
		Versions: s.reader,
	})
	require.NoError(t, err)

	server := httptest.NewServer(httpapi.New(agg,
		httpapi.WithLegacyReader(s.reader),
		httpapi.WithAuthorizer(httpapi.NewOpenAuthorizer()),
	).Routes())
	t.Cleanup(server.Close)

	resp, err := http.Get(server.URL + "/ohlcv/" + altfeed.SymbolFull + "?start_date=20260302&end_date=20260306")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var body struct {
		OHLCV []market.OHLCV `json:"ohlcv"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	require.Len(t, body.OHLCV, 5)
	assert.Equal(t, float64(1000)*100, body.OHLCV[0].Volume)
	assert.Equal(t, 50.0, body.OHLCV[0].Close)
}

// 缺失模式：源侧未披露成交额的那些行，写面落的是 **NULL**（不是 0）。
//
// 这条同时也是 ADR-0016 记录的裂缝：`market.OHLCV.Turnover` 是值类型，
// 兼容读面 `store.ReadBars` 扫 NULL 会失败 —— 缺失语义在契约里没有承载位。
// 用例把这件事钉成事实（读面**报错**），而不是留一句「大概会出问题」。
func TestAcceptance_UndisclosedTurnoverLandsAsNullAndTheReadFaceRejectsIt(t *testing.T) {
	s := newScratch(t)
	runner := s.runner(t)
	_, err := runJob(t, runner, ingest.DataTypeOHLCDaily, []string{altfeed.SymbolPartial})
	require.NoError(t, err)

	var nulls int
	require.NoError(t, s.pool.QueryRow(context.Background(),
		"SELECT COUNT(*) FROM "+s.name+".ohlcv_daily_qfq WHERE turnover IS NULL").Scan(&nulls))
	assert.Equal(t, 3, nulls, "五日窗口里偶数序号日未披露 ⇒ 3 行 NULL")

	from := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 3, 6, 0, 0, 0, 0, time.UTC)
	bars, err := s.reader.ReadBars(context.Background(), []string{altfeed.SymbolPartial}, from, to, market.Freq1d)
	require.Error(t, err, "契约里的 Turnover 是值类型，NULL 读不出来")
	assert.Empty(t, bars)
	assert.Contains(t, err.Error(), "read daily bars")
}

// 反证钉子（本次验收的核心结论）：**新数据类型**仍然写死在核心。
//
// 这里的源完全按挂载面办事（登记 + 配置 + 声明），挂载、取数、闸门全过；
// 卡住它的是 `store.writeSpecs` —— 那张 `data_type → 表/列/PK` 的硬编码表。
// 报错是 `ErrUnmappedDataType`，不是「源写错了」。
func TestAcceptance_NewDataTypeIsStillHardcodedInTheWriteFace(t *testing.T) {
	s := newScratch(t)

	var once sync.Once
	var regErr error
	once.Do(func() {
		regErr = ingest.RegisterModule(ingest.SourceModule{
			Name:    "altfeed_probe",
			Factory: func(ingest.MountContext) (ingest.DataSourceAdapter, error) { return newProbeAdapter(), nil },
		})
	})
	if regErr != nil {
		require.ErrorIs(t, regErr, ingest.ErrModuleAlreadyRegistered, "登记只允许撞重名（同进程重复跑用例）")
	}

	cfg, err := ingest.ParseMountConfig([]string{
		"DATA_SOURCES=altfeed_probe",
		"DATA_SOURCE_ALTFEED_PROBE_ENABLED=true",
	})
	require.NoError(t, err, "配置解析认这个模块，说明登记面是通的")
	reg, err := assembly.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err, "挂载面接受一个全新 data_type 的源")

	runner := syncjob.NewRunner(assembly.Pipeline(reg, s.writer, nil))
	_, err = runJob(t, runner, probeDataType, []string{"600002.SH"})
	require.Error(t, err)
	assert.ErrorIs(t, err, store.ErrUnmappedDataType,
		"新 data_type 撞的是写面的硬编码映射表，不是挂载面")
	assert.Contains(t, err.Error(), probeDataType)
}

// —— 反证用的「新 data_type」模块 ——

const probeDataType = "altfeed_probe_daily"

// probeAdapter 只实现接入面要求的那 9 个方法 + 4 个注册方法，不碰任何核心
// 逻辑：它证明「源这一侧该做的都做了，仍然会被写面挡下」。
type probeAdapter struct{ ingest.AdapterBase }

func newProbeAdapter() *probeAdapter {
	return &probeAdapter{AdapterBase: ingest.NewAdapterBase("altfeed_probe", true)}
}

func (a *probeAdapter) SupportedTypes() []string { return []string{probeDataType} }

func (a *probeAdapter) Declarations() []ingest.ConnectorDeclaration {
	return []ingest.ConnectorDeclaration{{
		DataType:      probeDataType,
		TimeSemantics: market.VisibleAfterClose,
		VisibleField:  ingest.VisibleFieldTradeTime,
		Frequency:     market.FreqSpecDaily,
	}}
}

func (a *probeAdapter) Schema(dataType string) (ingest.DataSchema, error) {
	return ingest.DataSchema{DataType: dataType, Fields: []ingest.SchemaField{
		{Name: "close", Type: "float", Required: true, Unit: "yuan"},
	}}, nil
}

func (a *probeAdapter) Type() ingest.AdapterType          { return ingest.AdapterTypeHTTP }
func (a *probeAdapter) RateLimit() ingest.RateLimitConfig { return ingest.RateLimitConfig{} }
func (a *probeAdapter) HealthCheck(context.Context) error { return nil }

func (a *probeAdapter) Fetch(_ context.Context, req ingest.FetchRequest) (*ingest.FetchResponse, error) {
	items := make([]ingest.DataItem, 0, 2)
	for i := 0; i < 2; i++ {
		items = append(items, ingest.DataItem{
			Symbol:    req.Symbols[0],
			TradeTime: time.Date(2026, 3, 2+i, 0, 0, 0, 0, time.UTC),
			Data:      map[string]interface{}{"close": 10.0 + float64(i)},
		})
	}
	return &ingest.FetchResponse{Source: "altfeed_probe", Items: items, FetchedAt: time.Now().UTC()}, nil
}
