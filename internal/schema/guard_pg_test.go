package schema_test

// 受保护约束回填（`schema.ApplyGuardedConstraints`）的真库腿。
//
// 默认 `go test ./...` 不连库：只读 `DATA_TEST_DSN`（库名必须以 `_test` 结尾，
// 复用 `replayDSN` 的判定）。隔离手段同重放套件：临时 schema + 用完 DROP。
//
// 覆盖两件事（ADR-0009「既有库回填路径」）：
//   - 无约束的 legacy 表 → 执行后 NOT NULL 与 CHECK 都在位，且再跑一次是 no-op；
//   - 有违规值的表 → 约束**不加**、列仍可空，WARN 带上违规行数与样例。

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/schema"
)

func TestApplyGuardedConstraints_AddsMissingConstraints(t *testing.T) {
	pool, table := guardedScratchTable(t, []string{"SSE", "SZSE"})

	var warnings []string
	warnf := func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) }

	require.NoError(t, schema.ApplyGuardedConstraint(context.Background(), pool, guardedConstraint(table), warnf))
	assert.Empty(t, warnings, "干净数据不该产生告警")

	constraint := guardedConstraint(table)
	exists, err := constraintExists(context.Background(), pool, table, constraint.Name)
	require.NoError(t, err)
	assert.True(t, exists, "CHECK 应被补上")
	assert.True(t, columnNotNull(context.Background(), pool, table, "exchange"), "NOT NULL 应被补上")

	// 幂等：再跑一次不报错、不重复加约束。
	require.NoError(t, schema.ApplyGuardedConstraint(context.Background(), pool, constraint, warnf))
	assert.Empty(t, warnings)
	var n int
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT count(*) FROM pg_constraint WHERE conname = $1 AND conrelid = to_regclass($2)`,
		constraint.Name, table).Scan(&n))
	assert.Equal(t, 1, n)
}

func TestApplyGuardedConstraints_SkipsAndWarnsOnDirtyData(t *testing.T) {
	pool, table := guardedScratchTable(t, []string{"SSE", "NYSE"})

	var warnings []string
	warnf := func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) }

	require.NoError(t, schema.ApplyGuardedConstraint(context.Background(), pool, guardedConstraint(table), warnf))

	constraint := guardedConstraint(table)
	exists, err := constraintExists(context.Background(), pool, table, constraint.Name)
	require.NoError(t, err)
	assert.False(t, exists, "有违规值时不许加约束")
	assert.False(t, columnNotNull(context.Background(), pool, table, "exchange"), "有违规值时不许收紧 NOT NULL")

	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "1 行违规")
	assert.Contains(t, warnings[0], "NYSE", "样例值要能定位违规行")
}

// 权重非正的回填（ADR-0015）：legacy 表没有这条 CHECK 时由启动期补上；
// 补上之后「直接 SQL 插 0」必须被库拒——这是「库级结构性事实」而非应用层纪律。
func TestApplyGuardedConstraints_BackfillsIndexWeightCheck(t *testing.T) {
	pool, table := guardedWeightTable(t, []any{nil, 3.1}, []string{"600519.SH", "600000.SH"})

	var warnings []string
	warnf := func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) }

	constraint := weightConstraint(table)
	require.NoError(t, schema.ApplyGuardedConstraint(context.Background(), pool, constraint, warnf))
	assert.Empty(t, warnings, "干净数据不该产生告警")

	exists, err := constraintExists(context.Background(), pool, table, constraint.Name)
	require.NoError(t, err)
	assert.True(t, exists, "权重 CHECK 应被补上")

	// 补上之后：0 与非有限值被库拒（23514），NULL 仍可写。
	for _, bad := range []string{"0", "'NaN'::float8", "'Infinity'::float8", "'-Infinity'::float8"} {
		_, err = pool.Exec(context.Background(),
			"INSERT INTO "+table+" (index_code, symbol, in_date, weight) VALUES ('000300.SH','000001.SZ','2021-01-29',"+bad+")")
		require.Error(t, err, "补上约束后 weight=%s 必须被库拒", bad)
		var pgErr *pgconn.PgError
		require.ErrorAs(t, err, &pgErr)
		assert.Equal(t, "23514", pgErr.Code, "weight=%s", bad)
		assert.Equal(t, constraint.Name, pgErr.ConstraintName)
	}

	_, err = pool.Exec(context.Background(),
		"INSERT INTO "+table+" (index_code, symbol, in_date, weight) VALUES ('000300.SH','600036.SH','2021-01-29',NULL)")
	require.NoError(t, err, "NULL 权重必须仍可写")

	// 幂等：再跑一次不报错、不重复加约束。
	require.NoError(t, schema.ApplyGuardedConstraint(context.Background(), pool, constraint, warnf))
	assert.Empty(t, warnings)
}

// 既有库里已经有 0 权重（历史脏数据）时：**不加约束、只告警**，不击穿启动。
func TestApplyGuardedConstraints_WeightCheckSkipsDirtyData(t *testing.T) {
	pool, table := guardedWeightTable(t, []any{0}, []string{"600519.SH"})

	var warnings []string
	warnf := func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) }

	constraint := weightConstraint(table)
	require.NoError(t, schema.ApplyGuardedConstraint(context.Background(), pool, constraint, warnf))

	exists, err := constraintExists(context.Background(), pool, table, constraint.Name)
	require.NoError(t, err)
	assert.False(t, exists, "有 0 权重行时不许加约束")

	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "1 行违规")
	assert.Contains(t, warnings[0], "0", "样例值要能定位到那行 0 权重")
}

func weightConstraint(table string) schema.GuardedConstraint {
	return schema.GuardedConstraint{
		Table:  table,
		Column: "weight",
		Name:   "ck_index_constituents_weight",
		Check: "weight IS NULL OR (weight > 0" +
			" AND weight <> 'NaN'::float8" +
			" AND weight < 'Infinity'::float8)",
	}
}

// guardedScratchTable 建一张**没有约束的 legacy 形状** trading_calendar，
// 灌入给定 exchange 值，返回池与临时表名。
func guardedScratchTable(t *testing.T, exchanges []string) (*pgxpool.Pool, string) {
	t.Helper()

	pool, scratch := guardedScratchSchema(t)
	table := scratch + ".trading_calendar"
	_, err := pool.Exec(context.Background(), `CREATE TABLE `+table+` (
		trade_date DATE PRIMARY KEY,
		exchange VARCHAR(10) DEFAULT 'SSE',
		is_trading_day BOOLEAN DEFAULT TRUE
	)`)
	require.NoError(t, err)
	for i, ex := range exchanges {
		_, err := pool.Exec(context.Background(), "INSERT INTO "+table+" (trade_date, exchange) VALUES ($1, $2)",
			time.Date(2026, time.January, 5+i, 0, 0, 0, 0, time.UTC), ex)
		require.NoError(t, err)
	}
	return pool, table
}

// guardedWeightTable 建一张**没有 weight CHECK 的 legacy 形状** index_constituents，
// 灌入给定权重（`nil` 表示 NULL）。
func guardedWeightTable(t *testing.T, weights []any, symbols []string) (*pgxpool.Pool, string) {
	t.Helper()

	pool, scratch := guardedScratchSchema(t)
	table := scratch + ".index_constituents"
	_, err := pool.Exec(context.Background(), `CREATE TABLE `+table+` (
		id SERIAL PRIMARY KEY,
		index_code VARCHAR(20) NOT NULL,
		symbol VARCHAR(20) NOT NULL,
		in_date DATE,
		out_date DATE,
		weight DOUBLE PRECISION,
		created_at TIMESTAMPTZ DEFAULT NOW()
	)`)
	require.NoError(t, err)
	for i, w := range weights {
		_, err := pool.Exec(context.Background(),
			"INSERT INTO "+table+" (index_code, symbol, in_date, weight) VALUES ($1, $2, $3, $4)",
			"000300.SH", symbols[i], time.Date(2021, time.January, 29, 0, 0, 0, 0, time.UTC), w)
		require.NoError(t, err)
	}
	return pool, table
}

// guardedScratchSchema 建一个临时 schema（用完 DROP），返回池与带引号的 schema 名。
func guardedScratchSchema(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()

	dsn, skip, err := replayDSN(os.Getenv)
	require.NoError(t, err, "DATA_TEST_DSN 已设置但无法解析")
	if skip != "" {
		t.Skip(skip)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	require.NoError(t, pool.Ping(pingCtx), "DATA_TEST_DSN 已设置但连不上（fail-loud）")

	name := fmt.Sprintf("guard_test_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{name}.Sanitize()
	_, err = pool.Exec(ctx, "CREATE SCHEMA "+quoted)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+quoted+" CASCADE")
	})
	return pool, quoted
}

func guardedConstraint(table string) schema.GuardedConstraint {
	return schema.GuardedConstraint{
		Table:   table,
		Column:  "exchange",
		Name:    "ck_trading_calendar_exchange",
		Allowed: []string{"SSE", "SZSE", "BSE"},
		NotNull: true,
	}
}

func constraintExists(ctx context.Context, pool *pgxpool.Pool, table, name string) (bool, error) {
	var exists bool
	err := pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = $1 AND conrelid = to_regclass($2))`,
		name, table).Scan(&exists)
	return exists, err
}

func columnNotNull(ctx context.Context, pool *pgxpool.Pool, table, column string) bool {
	var notNull bool
	err := pool.QueryRow(ctx,
		`SELECT attnotnull FROM pg_attribute
		 WHERE attrelid = to_regclass($1) AND attname = $2 AND attnum > 0 AND NOT attisdropped`,
		table, column).Scan(&notNull)
	if err != nil {
		return false
	}
	return notNull
}
