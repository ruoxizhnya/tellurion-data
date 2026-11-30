// 本文件是 hypertable 的**真库腿**：只在 W1-02 的钉版本 TimescaleDB 验证容器
// （`tellurion:deploy/timescale-verify`，`127.0.0.1:15433`）上跑。
//
// 为什么不用 `DATA_TEST_DSN` 的通用 PG：宿主原生 PG16 没有 TimescaleDB，
// hypertable 与 chunk exclusion 在它上面根本不存在，跑出来的"通过"是假的
// （ADR-047 D1/D7）。所以这里读两个专用变量，且都要求库名以 `_test` 结尾：
//
//	TIMESCALE_TEST_DSN      装有 timescaledb 的临时库：应用本仓 DDL + 0002 迁移，
//	                        断言扩展门槛、hypertable 清单、chunk exclusion 计划；
//	TIMESCALE_TEST_BARE_DSN 用 `TEMPLATE template0` 建的空库（无扩展）：断言
//	                        `timescale.Boot` fail-closed 且错误文本带修复命令。
//
// 未设置变量时按本仓约定自动 skip（本地无容器、CI 无扩展都靠这条）。
package timescale_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"tellurion-data/internal/schema"
	"tellurion-data/internal/timescale"
)

const (
	// 证据窗口：10 天数据 → 10 个日 chunk，查 1 小时窗口必须剪掉 9 个。
	planSeedFrom = "2026-01-01T00:00:00Z"
	planSeedTo   = "2026-01-10T23:59:00Z"
	planWindowAt = "2026-01-03T00:00:00Z"
)

// TestHypertableBootAndChunkExclusion 是 D-02 的真库验收腿：
// 应用本仓 DDL → 跑 `migrations/0002_*` → 扩展门槛 → hypertable 清单 →
// 时间窗口查询命中 chunk exclusion。
func TestHypertableBootAndChunkExclusion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	pool := openTimescalePool(t, "TIMESCALE_TEST_DSN")
	defer pool.Close()

	applySchemaStatements(ctx, t, pool)
	applyMigration(ctx, t, pool, "0002_market_hypertables.sql")

	// 门槛：扩展版本必须达到 MinVersion，且是本容器钉的那个版本。
	version, err := timescale.Boot(ctx, pool)
	if err != nil {
		t.Fatalf("Boot 在钉版本容器上失败：%v", err)
	}
	if version != timescale.MinVersion {
		t.Fatalf("扩展版本 = %q，与 W1-02 钉版本 %q 不一致（证据可复现性依赖版本一致）", version, timescale.MinVersion)
	}

	missing, err := timescale.VerifyHypertables(ctx, pool)
	if err != nil {
		t.Fatalf("VerifyHypertables 失败：%v", err)
	}
	if len(missing) != 0 {
		t.Fatalf("这些表还不是 hypertable：%v", missing)
	}

	// 幂等：同一份迁移再跑一遍不得报错、不得重建 chunk。
	applyMigration(ctx, t, pool, "0002_market_hypertables.sql")

	seedMinuteRows(ctx, t, pool)
	chunks := countChunks(ctx, t, pool, "ohlcv_minute")
	if chunks < 10 {
		t.Fatalf("chunk 数 = %d，少于 10：证据要求跨多 chunk 才谈得上排除", chunks)
	}

	plan := explainWindow(ctx, t, pool)
	if !strings.Contains(plan, "Chunks excluded") {
		t.Fatalf("计划里没有 chunk exclusion：\n%s", plan)
	}
	if strings.Contains(plan, "Seq Scan on market.ohlcv_minute") {
		t.Fatalf("计划扫了父表而不是 chunk：\n%s", plan)
	}

	excluded := parseExcluded(t, plan)
	if excluded != chunks-1 {
		t.Fatalf("排除 chunk 数 = %d，want %d（总 %d 个 chunk 只该剩 1 个）：\n%s", excluded, chunks-1, chunks, plan)
	}
}

// TestBootFailsClosedOnBareDatabase 是真库上的 fail-closed 腿：
// 空库（无扩展）必须让 Boot 失败，且错误文本自带 `CREATE EXTENSION` 修复命令。
func TestBootFailsClosedOnBareDatabase(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	pool := openTimescalePool(t, "TIMESCALE_TEST_BARE_DSN")
	defer pool.Close()

	// 前置自证：这个库确实没有扩展（否则断言的是别的东西）。
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_extension WHERE extname = $1`, timescale.ExtensionName).Scan(&count); err != nil {
		t.Fatalf("查 pg_extension 失败：%v", err)
	}
	if count != 0 {
		t.Fatalf("TIMESCALE_TEST_BARE_DSN 指向的库已装 %s：它必须是 TEMPLATE template0 建的空库", timescale.ExtensionName)
	}

	version, err := timescale.Boot(ctx, pool)
	if err == nil {
		t.Fatalf("无扩展库竟然 Boot 成功（版本 %q）：扩展缺失必须启动失败（ADR-047 D3）", version)
	}
	t.Logf("Boot 在无扩展库上的错误文本：%v", err)
	if !strings.Contains(err.Error(), timescale.RepairSQL(timescale.KindMissing)) {
		t.Fatalf("错误文本缺修复命令 %q：\n%s", timescale.RepairSQL(timescale.KindMissing), err.Error())
	}

	// 扩展缺失时形态检查也不得假装通过。
	if _, err := timescale.VerifyHypertables(ctx, pool); err == nil {
		t.Fatalf("无扩展库竟然能查 hypertable 缺席清单：应显式报错")
	}
}

// openTimescalePool 打开并 ping 一个只读环境变量指定的库。
func openTimescalePool(t *testing.T, env string) *pgxpool.Pool {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv(env))
	if dsn == "" {
		t.Skipf("%s 未设置：hypertable 的 [Q] 腿只在本机 W1-02 钉版本容器（127.0.0.1:15433）上跑，"+
			"不得用宿主原生 PG16 冒充（ADR-047 D1/D7）", env)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("%s 无法解析：%v", env, err)
	}
	if name := cfg.ConnConfig.Database; !strings.HasSuffix(name, "_test") {
		t.Fatalf("%s 指向的库名 %q 不以 _test 结尾：拒绝在非测试库上跑迁移", env, name)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("%s 建池失败：%v", env, err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("%s 连不上（fail-loud）：%v", env, err)
	}
	return pool
}

// applySchemaStatements 用本仓唯一 DDL 入口建表（等价于服务启动时的行为）。
func applySchemaStatements(ctx context.Context, t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for i, stmt := range schema.Statements() {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("应用 schema.Statements()[%d] 失败：%v\n%s", i, err, stmt)
		}
	}
}

// applyMigration 原样执行迁移文件（运维真正跑的那份）。
// 用简单协议是为了让多语句脚本一次下发；扩展协议不接受多语句。
func applyMigration(ctx context.Context, t *testing.T, pool *pgxpool.Pool, name string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
	if err != nil {
		t.Fatalf("读 migrations/%s: %v", name, err)
	}
	if _, err := pool.Exec(ctx, string(raw), pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatalf("执行 migrations/%s 失败：%v", name, err)
	}
}

// seedMinuteRows 写入 10 天 × 每分钟 × 2 只票的分钟线（可重跑，撞键即跳过）。
func seedMinuteRows(ctx context.Context, t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	_, err := pool.Exec(ctx, `
INSERT INTO market.ohlcv_minute (symbol, ts, open, high, low, close, volume)
SELECT s.symbol, ts, 100, 101, 99, 100, 1000
FROM (VALUES ('V04A'), ('V04B')) AS s(symbol)
CROSS JOIN generate_series($1::timestamptz, $2::timestamptz, interval '1 minute') AS ts
ON CONFLICT (symbol, ts) DO NOTHING`, planSeedFrom, planSeedTo)
	if err != nil {
		t.Fatalf("写入分钟线样本失败：%v", err)
	}
	if _, err := pool.Exec(ctx, `ANALYZE market.ohlcv_minute`); err != nil {
		t.Fatalf("ANALYZE 失败：%v", err)
	}
}

// countChunks 返回某张 hypertable 的 chunk 数。
func countChunks(ctx context.Context, t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	err := pool.QueryRow(ctx, `SELECT count(*) FROM timescaledb_information.chunks
WHERE hypertable_schema = $1 AND hypertable_name = $2`, timescale.Domain, table).Scan(&n)
	if err != nil {
		t.Fatalf("查 chunk 数失败：%v", err)
	}
	return n
}

// explainWindow 用**通用计划**跑一次 1 小时窗口的 EXPLAIN，返回整段计划文本。
//
// 为什么必须走"预备语句 + force_generic_plan"：常量条件在**计划期**就定值，
// 计划里不会出现 `Chunks excluded` 行；只有参数化的通用计划才会在启动期排除
// chunk。pgx 的未命名语句带参会退化成自定义计划，所以这里显式 Prepare 一条
// 具名语句再 EXPLAIN EXECUTE（与 `tellurion:deploy/timescale-verify/smoke.sql` 同一口径）。
func explainWindow(ctx context.Context, t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("取连接失败：%v", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, `SET plan_cache_mode = force_generic_plan`); err != nil {
		t.Fatalf("设置 plan_cache_mode 失败：%v", err)
	}
	from, err := time.Parse(time.RFC3339, planWindowAt)
	if err != nil {
		t.Fatalf("解析窗口起点：%v", err)
	}
	if _, err := conn.Conn().Prepare(ctx, "v04_minute_window",
		`SELECT count(*), avg(close) FROM market.ohlcv_minute WHERE ts >= $1 AND ts < $2`); err != nil {
		t.Fatalf("预备语句失败：%v", err)
	}
	// EXPLAIN EXECUTE 的实参在服务端被描述成 0 个占位符，所以这里把窗口写成
	// 时间戳字面量（值本身仍来自 planWindowAt，不是硬编码的"证据特调"）。
	explain := fmt.Sprintf(
		`EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) EXECUTE v04_minute_window(timestamptz '%s', timestamptz '%s')`,
		from.Format("2006-01-02T15:04:05Z07:00"),
		from.Add(time.Hour).Format("2006-01-02T15:04:05Z07:00"))
	rows, err := conn.Query(ctx, explain)
	if err != nil {
		t.Fatalf("EXPLAIN 失败：%v", err)
	}
	defer rows.Close()

	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("扫描计划行失败：%v", err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("读取计划失败：%v", err)
	}
	return strings.Join(lines, "\n")
}

// excludedChunkRE 抓 `Chunks excluded during startup: N`。
var excludedChunkRE = regexp.MustCompile(`Chunks excluded during startup: (\d+)`)

// parseExcluded 从计划文本里读排除的 chunk 数。
func parseExcluded(t *testing.T, plan string) int {
	t.Helper()
	m := excludedChunkRE.FindStringSubmatch(plan)
	if m == nil {
		t.Fatalf("计划里找不到 `Chunks excluded during startup: N`：\n%s", plan)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("排除 chunk 数无法解析 %q：%v", m[1], err)
	}
	return n
}
