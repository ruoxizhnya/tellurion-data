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
	_, runner := s.mount(t)
	return runner
}

// mount 与 runner 同一套装配，额外把注册表带出来：读面声明（DATA-READ-SPEC-REGISTRY）
// 要从它取形状，读面用例不能自己手抄一份。
//
// `sources` 省略时挂 altfeed；读面用例要挂探针模块，显式传名字。
func (s *scratch) mount(t *testing.T, sources ...string) (*ingest.Registry, *syncjob.Runner) {
	t.Helper()
	require.NoError(t, altfeed.Register())

	if len(sources) == 0 {
		sources = []string{"altfeed"}
	}
	cfgLines := []string{"DATA_SOURCES=" + strings.Join(sources, ",")}
	for _, name := range sources {
		cfgLines = append(cfgLines, "DATA_SOURCE_"+strings.ToUpper(name)+"_ENABLED=true")
	}
	cfg, err := ingest.ParseMountConfig(cfgLines)
	require.NoError(t, err)

	reg, err := assembly.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err)

	clock := func() time.Time { return time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC) }
	return reg, syncjob.NewRunner(assembly.Pipeline(reg, s.writer, clock))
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
	require.NotNil(t, bars[0].Turnover)
	assert.Equal(t, float64(7000), *bars[0].Turnover, "千元 → 元")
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

// 缺失模式：源侧未披露成交额的那些行，写面落的是 **NULL**（不是 0），
// 读面读回来是 **nil**（不是 0），二者在结果里可分。
//
// 这条是 `DATA-OHLCV-NULLABLE-FIELDS` 的验收，口径是「缺要在结果里可表达」：
// 源端不披露成交额是合法的，所以读面**不许报错**（以前契约是值类型，扫 NULL 直接
// 失败）、也**不许折 0**（那等于凭空发明一个成交额）。反证：读面把 `turnover`
// 换回 `COALESCE(turnover, 0)`，本用例立刻红在「nil 变成了 0」。
func TestAcceptance_UndisclosedTurnoverLandsAsNullAndReadsBackAsNil(t *testing.T) {
	s := newScratch(t)
	runner := s.runner(t)
	_, err := runJob(t, runner, ingest.DataTypeOHLCDaily, []string{altfeed.SymbolPartial})
	require.NoError(t, err)

	var nulls int
	require.NoError(t, s.pool.QueryRow(context.Background(),
		"SELECT COUNT(*) FROM "+s.name+".ohlcv_daily_qfq WHERE turnover IS NULL").Scan(&nulls))
	assert.Equal(t, 3, nulls, "五日窗口里偶数序号日未披露 ⇒ 3 行 NULL")
	// 写面不许把「未披露」折成 0：显式 0 的行数必须是 0（源侧没有一天披露 0）。
	var zeros int
	require.NoError(t, s.pool.QueryRow(context.Background(),
		"SELECT COUNT(*) FROM "+s.name+".ohlcv_daily_qfq WHERE turnover = 0").Scan(&zeros))
	assert.Zero(t, zeros, "未披露必须落 NULL，不许落 0")

	from := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 3, 6, 0, 0, 0, 0, time.UTC)
	bars, err := s.reader.ReadBars(context.Background(), []string{altfeed.SymbolPartial}, from, to, market.Freq1d)
	require.NoError(t, err, "缺成交额是合法源端行为，读面不许整条失败")
	require.Len(t, bars, 5)

	// 交易日升序：i=0,2,4 未披露（nil），i=1,3 披露（千元 → 元）。
	for i, want := range []*float64{nil, floatPtr(14000), nil, floatPtr(28000), nil} {
		if want == nil {
			assert.Nil(t, bars[i].Turnover, "第 %d 根 bar 的成交额未披露 ⇒ nil（不是 0）", i)
			continue
		}
		require.NotNil(t, bars[i].Turnover, "第 %d 根 bar 的成交额已披露", i)
		assert.Equal(t, *want, *bars[i].Turnover, "第 %d 根 bar 的成交额（千元 → 元）", i)
	}

	// 「缺」与「确为 0」必须可分：这五根 bar 里没有一根是 0。
	for i := range bars {
		if bars[i].Turnover != nil {
			assert.NotZero(t, *bars[i].Turnover, "第 %d 根被读成 nil 的行不许退化成 0", i)
		}
	}

	// wire 口径：G3 兼容读面的 JSON 里，未披露的行**没有** `turnover` 键
	// （缺键 = 未知），披露的行带着数；任何一侧都不许出现 `"turnover":0`。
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

	resp, err := http.Get(server.URL + "/ohlcv/" + altfeed.SymbolPartial + "?start_date=20260302&end_date=20260306")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var raw struct {
		OHLCV []map[string]any `json:"ohlcv"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&raw))
	require.Len(t, raw.OHLCV, 5)
	for i, row := range raw.OHLCV {
		value, present := row["turnover"]
		if i%2 == 0 {
			assert.False(t, present, "第 %d 行未披露 ⇒ 报文里缺 turnover 键，得到 %v", i, value)
			continue
		}
		require.True(t, present, "第 %d 行已披露 ⇒ 报文里必须有 turnover 键", i)
		assert.NotZero(t, value, "第 %d 行的 turnover 不许被折成 0", i)
	}
}

// floatPtr 造一个可空成交额（nil 表示「未披露」）。
func floatPtr(v float64) *float64 { return &v }

// 声明驱动读面（DATA-READ-SPEC-REGISTRY）：**只有登记 + 声明**，新 data_type
// 就能从 `GET /declared/{data_type}` 读出来，不写任何 serving 代码。
//
// 同时钉住三条与写面一致的口径：
//   - NULL 原样出（未披露 ⇒ `nil`/`null`，不是 0）；
//   - PIT 由**声明的锚点列**推（`visible_at <= as_of`），被挡下的行计数返回；
//   - 没声明读面形状的 data_type ⇒ `ErrDataTypeNotDeclared`（404），不是空结果。
//
// 反证：把 `ReadSpecs` 声明删掉 ⇒ 本用例第一步就红（`DeclaredDataTypes` 为空）；
// 把读面 SQL 改成 `COALESCE(turnover, 0)` ⇒ 第二行拿到 0 而不是 nil。
func TestAcceptance_DeclaredReadFaceServesNewDataType(t *testing.T) {
	registerProbeModules(t)
	s := newScratch(t)
	reg, runner := s.mount(t, probeModuleName)

	const symbol = "600519.SH"
	_, err := runJob(t, runner, probeDataType, []string{symbol})
	require.NoError(t, err)

	declared, err := store.NewDeclaredReader(s.reader, assembly.ReadSpecs(reg))
	require.NoError(t, err)
	require.Equal(t, []string{probeDataType}, declared.DeclaredDataTypes(),
		"只有声明了读面形状的 data_type 才可读（noSpec 那个没声明）")

	from := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 3, 6, 0, 0, 0, 0, time.UTC)
	asOf := time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)

	read, err := declared.ReadDeclared(context.Background(), probeDataType, from, to, asOf)
	require.NoError(t, err)
	require.Len(t, read.Rows, 2)
	require.Zero(t, read.Dropped)
	require.Equal(t, []string{"symbol", "trade_date", "open", "high", "low", "close", "volume", "turnover", "visible_at"},
		read.Columns, "列集派生自写面声明（含可空列）")
	require.NotNil(t, read.Rows[0]["turnover"], "第一天披露了成交额")
	require.Nil(t, read.Rows[1]["turnover"], "第二天未披露 ⇒ nil（不是 0）")

	// 没声明读面：明确拒绝，而不是「空数据」。
	_, err = declared.ReadDeclared(context.Background(), noSpecDataType, from, to, asOf)
	require.ErrorIs(t, err, serving.ErrDataTypeNotDeclared)

	// PIT 锚点缺失不许拿墙钟顶替。
	_, err = declared.ReadDeclared(context.Background(), probeDataType, from, to, time.Time{})
	require.ErrorIs(t, err, store.ErrPITAsOfRequired)

	// as_of 早于可见时刻 ⇒ 行全部被挡，且**计数**可见。
	// 锚点不是本用例拍的：它由接入口径（VisibleAfterClose）+ 声明给出，读面只照着筛。
	hidden, err := declared.ReadDeclared(context.Background(), probeDataType, from, to,
		time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Empty(t, hidden.Rows, "as_of 早于可见时刻 ⇒ 一行都不可见")
	require.Equal(t, 2, hidden.Dropped, "被 PIT 挡下的行必须计数，不许无声消失")

	// 同一条链走到 HTTP 面：JSON 里未披露是 `null`，不是 0。
	agg, err := serving.New(serving.Options{
		Bars:     s.reader,
		Universe: s.reader,
		Calendar: s.reader,
		Versions: s.reader,
	})
	require.NoError(t, err)
	server := httptest.NewServer(httpapi.New(agg,
		httpapi.WithDeclaredReads(declared),
		httpapi.WithAuthorizer(httpapi.NewOpenAuthorizer()),
	).Routes())
	t.Cleanup(server.Close)

	resp, err := http.Get(server.URL + "/declared/" + probeDataType +
		"?start_date=2026-03-02T00:00:00Z&end_date=2026-03-06T00:00:00Z&as_of=2026-03-09T00:00:00Z")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var body struct {
		DataType string           `json:"data_type"`
		Columns  []string         `json:"columns"`
		Rows     []map[string]any `json:"rows"`
		Dropped  int              `json:"dropped_by_pit"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	require.Equal(t, probeDataType, body.DataType)
	require.Len(t, body.Rows, 2)
	require.Contains(t, body.Rows[0], "turnover")
	require.Nil(t, body.Rows[1]["turnover"], "未披露在 wire 上是 null，不是 0")

	// 未声明的 data_type ⇒ 404 + 明确错误码（不是 200 空数组）。
	missing, err := http.Get(server.URL + "/declared/" + noSpecDataType +
		"?start_date=2026-03-02T00:00:00Z&end_date=2026-03-06T00:00:00Z&as_of=2026-03-09T00:00:00Z")
	require.NoError(t, err)
	defer missing.Body.Close()
	require.Equal(t, http.StatusNotFound, missing.StatusCode)
}

// 验收（DATA-WRITE-SPEC-REGISTRY）：新 data_type **在模块声明了 WriteSpec 之后
// 必须能正常写入**。这是这次改造的验收标准——挂载面该做的（登记、声明、取数、
// 过闸门）加上写面形状声明，全链没有一行核心映射表需要改。
func TestAcceptance_DeclaredNewDataTypeWritesThrough(t *testing.T) {
	s := newScratch(t)
	registerProbeModules(t)

	cfg, err := ingest.ParseMountConfig([]string{
		"DATA_SOURCES=altfeed_probe",
		"DATA_SOURCE_ALTFEED_PROBE_ENABLED=true",
	})
	require.NoError(t, err)
	reg, err := assembly.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err, "挂载期校验必须接受一条形状自洽的声明")

	runner := syncjob.NewRunner(assembly.Pipeline(reg, s.writer, nil))
	res, err := runJob(t, runner, probeDataType, []string{"600002.SH"})
	require.NoError(t, err, "声明了 WriteSpec 的新 data_type 必须能正常写入")
	assert.Equal(t, 2, res.Fetched)
	assert.Equal(t, 2, res.Persisted)

	var rows int
	require.NoError(t, s.pool.QueryRow(context.Background(),
		"SELECT COUNT(*) FROM "+s.name+".ohlcv_daily_qfq WHERE symbol = '600002.SH'").Scan(&rows))
	assert.Equal(t, 2, rows, "新 data_type 的行必须真的落在声明的那张表里")

	// 启动期带库校验：DDL 已应用后，声明的表 / 列 / 类型都必须对得上。
	specs := assembly.WriteSpecs(reg)
	require.NoError(t, store.ValidateWriteSpecs(context.Background(), store.PoolQuerier(s.pool), s.name, specs))
}

// 反向用例：**只登记不声明**仍然 `ErrUnmappedDataType`。
//
// 这条防的是「不声明就默认放行」——那会把「谁都能写任何表」变成默认。
func TestAcceptance_UndeclaredNewDataTypeStillRejected(t *testing.T) {
	s := newScratch(t)
	registerProbeModules(t)

	cfg, err := ingest.ParseMountConfig([]string{
		"DATA_SOURCES=altfeed_nospec",
		"DATA_SOURCE_ALTFEED_NOSPEC_ENABLED=true",
	})
	require.NoError(t, err)
	reg, err := assembly.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err, "不声明 WriteSpec 不影响挂载（声明面与写面形状是两件事）")

	runner := syncjob.NewRunner(assembly.Pipeline(reg, s.writer, nil))
	_, err = runJob(t, runner, noSpecDataType, []string{"600003.SH"})
	require.Error(t, err)
	assert.ErrorIs(t, err, store.ErrUnmappedDataType, "未声明的 data_type 不许默认放行")
	assert.Contains(t, err.Error(), noSpecDataType)
}

// 启动期带库校验的四种失败面：表不存在 / 列不存在 / 数值列类型不对 / 日期列类型不对。
func TestAcceptance_WriteSpecDatabaseValidationRejectsDrift(t *testing.T) {
	s := newScratch(t)
	q := store.PoolQuerier(s.pool)
	ctx := context.Background()

	good := store.WriteSpec{
		DataType:    probeDataType,
		Table:       "ohlcv_daily_qfq",
		Columns:     []string{"symbol", "trade_date", "close"},
		PK:          []string{"symbol", "trade_date"},
		Numeric:     []string{"close"},
		DateColumns: []string{"trade_date"},
	}
	require.NoError(t, store.ValidateWriteSpecs(ctx, q, s.name, []store.WriteSpec{good}))

	missingTable := good
	missingTable.Table = "no_such_table"
	err := store.ValidateWriteSpecs(ctx, q, s.name, []store.WriteSpec{missingTable})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not exist")

	missingColumn := good
	missingColumn.Columns = []string{"symbol", "trade_date", "no_such_column"}
	missingColumn.Numeric = []string{"no_such_column"}
	err = store.ValidateWriteSpecs(ctx, q, s.name, []store.WriteSpec{missingColumn})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not exist on")

	wrongNumeric := good
	wrongNumeric.Columns = []string{"symbol", "trade_date", "close"}
	wrongNumeric.Numeric = []string{"symbol"}
	err = store.ValidateWriteSpecs(ctx, q, s.name, []store.WriteSpec{wrongNumeric})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "numeric column")

	wrongDate := good
	wrongDate.DateColumns = []string{"close"}
	err = store.ValidateWriteSpecs(ctx, q, s.name, []store.WriteSpec{wrongDate})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "date column")
}

// —— 验收用的两个「新 data_type」模块 ——

const (
	probeDataType   = "altfeed_probe_daily"
	noSpecDataType  = "altfeed_nospec_daily"
	probeModuleName = "altfeed_probe"
	noSpecModule    = "altfeed_nospec"
)

var probeRegisterOnce sync.Once

// registerProbeModules 只登记一次（同进程重复跑用例时不许撞重名报错）。
func registerProbeModules(t *testing.T) {
	t.Helper()
	var regErr error
	probeRegisterOnce.Do(func() {
		regErr = ingest.RegisterModule(ingest.SourceModule{
			Name: probeModuleName,
			Factory: func(ingest.MountContext) (ingest.DataSourceAdapter, error) {
				return newProbeAdapter(probeModuleName, probeDataType), nil
			},
			WriteSpecs: []ingest.WriteSpec{{
				DataType:    probeDataType,
				Table:       "ohlcv_daily_qfq",
				Columns:     []string{"symbol", "trade_date", "open", "high", "low", "close", "volume", "turnover", "visible_at"},
				PK:          []string{"symbol", "trade_date"},
				Numeric:     []string{"open", "high", "low", "close", "volume", "turnover"},
				DateColumns: []string{"trade_date"},
			}},
			// 读面声明（DATA-READ-SPEC-REGISTRY）：只补「区间列 + 可见时间锚点」，
			// 列集派生自上面的 WriteSpec。**没有这一条，这个 data_type 进得来读不出去**
			// （`GET /declared/{data_type}` 404）——反证用例钉的正是这件事。
			ReadSpecs: []ingest.ReadSpec{{
				DataType:      probeDataType,
				TimeColumn:    "trade_date",
				VisibleColumn: "visible_at",
			}},
		})
		if regErr == nil {
			regErr = ingest.RegisterModule(ingest.SourceModule{
				Name: noSpecModule,
				Factory: func(ingest.MountContext) (ingest.DataSourceAdapter, error) {
					return newProbeAdapter(noSpecModule, noSpecDataType), nil
				},
			})
		}
	})
	require.NoError(t, regErr)
}

// probeAdapter 只实现接入面要求的那 12 个方法，不碰任何核心逻辑。
type probeAdapter struct {
	ingest.AdapterBase
	dataType string
}

func newProbeAdapter(name, dataType string) *probeAdapter {
	return &probeAdapter{AdapterBase: ingest.NewAdapterBase(name, true), dataType: dataType}
}

func (a *probeAdapter) SupportedTypes() []string { return []string{a.dataType} }

func (a *probeAdapter) Declarations() []ingest.ConnectorDeclaration {
	return []ingest.ConnectorDeclaration{{
		DataType:      a.dataType,
		TimeSemantics: market.VisibleAfterClose,
		VisibleField:  ingest.VisibleFieldTradeTime,
		Frequency:     market.FreqSpecDaily,
	}}
}

func (a *probeAdapter) Schema(dataType string) (ingest.DataSchema, error) {
	return ingest.DataSchema{DataType: dataType, Fields: []ingest.SchemaField{
		{Name: "open", Type: "float", Required: true, Unit: "yuan"},
		{Name: "high", Type: "float", Required: true, Unit: "yuan"},
		{Name: "low", Type: "float", Required: true, Unit: "yuan"},
		{Name: "close", Type: "float", Required: true, Unit: "yuan"},
		{Name: "volume", Type: "float", Required: true, Unit: "share"},
		// turnover 可选：读面用例要靠它证明「NULL 原样出」——未披露就是 null，
		// 不是 0（`DATA-OHLCV-NULLABLE-FIELDS` 的同一把尺子）。
		{Name: "turnover", Type: "float", Required: false, Unit: "yuan"},
	}}, nil
}

func (a *probeAdapter) Type() ingest.AdapterType          { return ingest.AdapterTypeHTTP }
func (a *probeAdapter) RateLimit() ingest.RateLimitConfig { return ingest.RateLimitConfig{} }
func (a *probeAdapter) HealthCheck(context.Context) error { return nil }

func (a *probeAdapter) Fetch(_ context.Context, req ingest.FetchRequest) (*ingest.FetchResponse, error) {
	items := make([]ingest.DataItem, 0, 2)
	for i := 0; i < 2; i++ {
		base := 10.0 + float64(i)
		data := map[string]interface{}{
			"open":   base,
			"high":   base + 1,
			"low":    base - 1,
			"close":  base + 0.5,
			"volume": 1000.0 + float64(i),
		}
		if i == 0 {
			data["turnover"] = base * 1000
		}
		// 第二天的 turnover 故意不给 ⇒ 写面落 NULL、读面读回 nil（不是 0）。
		items = append(items, ingest.DataItem{
			Symbol:    req.Symbols[0],
			TradeTime: time.Date(2026, 3, 2+i, 0, 0, 0, 0, time.UTC),
			Data:      data,
		})
	}
	return &ingest.FetchResponse{Source: a.Name(), Items: items, FetchedAt: time.Now().UTC()}, nil
}
