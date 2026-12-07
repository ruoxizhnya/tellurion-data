package schema

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 权重的合法域必须是**库级**约束（ADR-0015）：只允许 NULL 或正有限值。
// 新库靠 `CREATE TABLE` 里的具名 CHECK，既有库靠 `GuardedConstraints()` 回填；
// 两处任一缺失、或谓词漏掉 NaN/±Inf 的任一条 ⇒ 本用例红。
//
// 为什么必须两处：`CREATE TABLE IF NOT EXISTS` 不会回改既有表，只写建表定义等于
// 新库有、老库没有；只写回填等于新库要等启动期才补上（且不幂等的地方会漏）。
// 为什么必须显式挡 NaN：Postgres 的 float8 排序把 NaN 当作大于一切非 NaN 值，
// `weight > 0` 对它为真——少一个 `<> 'NaN'` 就是「NaN 能进库」。
const indexWeightCheck = "weight IS NULL OR (weight > 0" +
	" AND weight <> 'NaN'::float8" +
	" AND weight < 'Infinity'::float8)"

func TestGuardedConstraints_RegisterIndexWeightCheck(t *testing.T) {
	entries := GuardedConstraints()
	var entry *GuardedConstraint
	for i := range entries {
		if entries[i].Table == marketSchema+".index_constituents" && entries[i].Column == "weight" {
			entry = &entries[i]
			break
		}
	}
	require.NotNil(t, entry, "index_constituents.weight 必须登记在回填清单里")
	assert.Equal(t, "ck_index_constituents_weight", entry.Name)
	assert.Equal(t, indexWeightCheck, entry.Check, "区间断言走 Check，不走白名单")
	assert.Empty(t, entry.Allowed, "Allowed 与 Check 二选一")
	assert.False(t, entry.NotNull, "NULL = 源端未披露，必须可空")

	// 建表定义里的同一条约束（文本跨行，所以按片段断言而不是整串）。
	var inDDL bool
	for _, s := range Statements() {
		if !strings.Contains(s, "CREATE TABLE IF NOT EXISTS market.index_constituents") {
			continue
		}
		if strings.Contains(s, "ck_index_constituents_weight") &&
			strings.Contains(s, "weight IS NULL OR (weight > 0") &&
			strings.Contains(s, "weight <> 'NaN'::float8") &&
			strings.Contains(s, "weight < 'Infinity'::float8") {
			inDDL = true
		}
	}
	assert.True(t, inDDL, "建表定义里必须有同一条具名 CHECK（新库不等启动期），且含 NaN/Inf 两条断言")
}

// A 集必须**恰好**是这 12 张：多一张 = 把 C 集偷放进门里；少一张 = 门有洞。
func TestASet_IsExactlyTheTwelveDeclaredTables(t *testing.T) {
	require.Equal(t, []string{
		"ohlcv_daily_qfq", "ohlcv_minute", "realtime_quote", "capital_flow",
		"sectors", "stock_sector_map", "top_list", "limit_up_pool",
		"announcements", "news", "hot_search", "global_ohlcv",
	}, ASetTables())
}

// TestVisibleAt 是 `I-V23.P1` / `E-V23-3` 的判据（`go test ./internal/schema -run TestVisibleAt -v`）。
//
// 两条腿：
//   - 物理列：A 集 12 张表都加 `visible_at`，可空、无默认（既有断言，原样保留）；
//   - 双时点：每个数据点同时携带 event_time（事实发生）与 knowledge_time
//     （可知时间 = `visible_at` 列口径），**缺 knowledge_time 的数据点不可用**。
func TestVisibleAt(t *testing.T) {
	// 每个 A 集成员都要有两条加列语句（market.\* 目标 + public.\* 今天），
	// 且列**可空**：出现 NOT NULL 或 DEFAULT 就是把「不知道」写成一个值。
	t.Run("adds a nullable column for every a-set table", func(t *testing.T) {
		stmts := VisibleAtStatements()
		require.Len(t, stmts, len(ASetTables())*2)

		for _, table := range ASetTables() {
			target := "ALTER TABLE IF EXISTS market." + table + " ADD COLUMN IF NOT EXISTS visible_at TIMESTAMPTZ"
			today := "ALTER TABLE IF EXISTS public." + table + " ADD COLUMN IF NOT EXISTS visible_at TIMESTAMPTZ"
			assert.Contains(t, stmts, target, "market.* 目标侧缺列：%s", table)
			assert.Contains(t, stmts, today, "public.* 今天侧缺列：%s", table)
		}
		for _, s := range stmts {
			assert.NotContains(t, strings.ToUpper(s), "NOT NULL",
				"visible_at 必须可空（§6.5 D1）：%s", s)
			assert.NotContains(t, strings.ToUpper(s), "DEFAULT",
				"visible_at 不许设默认值（默认值 = 把不知道写成一个时刻）：%s", s)
		}
	})

	// 双时点必须**两轴并存**：event_time 与 knowledge_time 各自保留，不许压成一列。
	t.Run("carries event time and knowledge time as two axes", func(t *testing.T) {
		event := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)     // trade_date
		knowledge := time.Date(2026, 1, 15, 7, 0, 0, 0, time.UTC) // 北京 15:00 可见

		dt, err := NewDualTime(event, knowledge)
		require.NoError(t, err)
		assert.Equal(t, event, dt.EventTime, "event_time 必须原样保留")
		assert.Equal(t, knowledge, dt.KnowledgeTime, "knowledge_time = visible_at 口径")
		assert.True(t, dt.Usable())
	})

	// 缺 knowledge_time 的数据点不得被当作可用（fail-closed）：构造即拒，
	// 零值对象也不可用；只有 event_time 时同样不可用。
	t.Run("missing knowledge time is never usable", func(t *testing.T) {
		event := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)

		_, err := NewDualTime(event, time.Time{})
		require.ErrorIs(t, err, ErrKnowledgeTimeMissing,
			"缺 knowledge_time 必须在构造处拒收，不许返回一个「看起来能用」的点")

		var zero DualTime
		assert.False(t, zero.Usable(), "零值双时点不可用")
		assert.False(t, zero.VisibleAsOf(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)),
			"零值双时点在任何 as_of 下都不可见")

		onlyEvent := DualTime{EventTime: event}
		assert.False(t, onlyEvent.Usable(), "只有 event_time 的数据点不可用")
		assert.False(t, onlyEvent.VisibleAsOf(event.Add(time.Hour)),
			"event_time 不许顶替 knowledge_time 判可见")
	})

	// 可见性只由 knowledge_time 决定：同一 event_time 下 knowledge_time 不同，
	// 判定必须不同（这条是「禁止再用 event_time 判可见性」的正面证据）。
	t.Run("event time never decides visibility", func(t *testing.T) {
		event := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
		asOf := time.Date(2026, 1, 15, 7, 0, 0, 0, time.UTC) // 恰好 = 收盘可见时刻

		beforeClose, err := NewDualTime(event, asOf.Add(-time.Minute))
		require.NoError(t, err)
		afterClose, err := NewDualTime(event, asOf.Add(time.Minute))
		require.NoError(t, err)

		assert.True(t, beforeClose.VisibleAsOf(asOf), "event_time 相同、knowledge_time 早 ⇒ 可见")
		assert.False(t, afterClose.VisibleAsOf(asOf), "event_time 相同、knowledge_time 晚 ⇒ 不可见")
	})
}

// TestPITSemantics 是 `I-V30.P2` / `E-V30-3` 的判据（`go test ./internal/schema -run TestPITSemantics -v`）。
//
// 它钉住三件事：
//   - **只有一个谓词**：`knowledge_time <= as_of` 的语义与 contracts 的
//     `market.OHLCV.VisibleBy` 逐点一致（data 不另造一套可见性语义）；
//   - **边界**：恰好等于 as_of 可见，晚 1ns 不可见；零值一律不可见；
//   - **时间轴是瞬间而不是墙钟**：同一瞬间的不同 Location 判定必须一致。
func TestPITSemantics(t *testing.T) {
	asOf := time.Date(2026, 1, 15, 7, 0, 0, 0, time.UTC) // 北京 15:00

	// 真值表：knowledge_time 相对 as_of 的五个位置 × 零值。
	vectors := []struct {
		name      string
		knowledge time.Time
		want      bool
	}{
		{"far before", asOf.Add(-24 * time.Hour), true},
		{"just before", asOf.Add(-time.Nanosecond), true},
		{"exactly at as_of", asOf, true},
		{"just after", asOf.Add(time.Nanosecond), false},
		{"far after", asOf.Add(24 * time.Hour), false},
		{"missing knowledge time", time.Time{}, false},
	}

	t.Run("agrees with the contracts predicate", func(t *testing.T) {
		for _, v := range vectors {
			t.Run(v.name, func(t *testing.T) {
				ref := market.OHLCV{VisibleAt: v.knowledge}.VisibleBy(asOf)
				got := KnowledgeTimeVisibleAsOf(v.knowledge, asOf)
				assert.Equal(t, v.want, got)
				assert.Equal(t, ref, got, "data 的谓词必须与 contracts 的 VisibleBy 同式")
				assert.Equal(t, ref, DualTime{KnowledgeTime: v.knowledge}.VisibleAsOf(asOf))
			})
		}
	})

	// 零值 as_of ⇒ 一律不可见（不猜「现在」）；这条与 normalize / store 的
	// 「零 as_of 直接报错」互补：谓词侧也不给一个「宽」的默认值。
	t.Run("zero as_of rejects everything", func(t *testing.T) {
		assert.False(t, KnowledgeTimeVisibleAsOf(asOf, time.Time{}))
	})

	// 判据在 UTC 下成立 = 比较的是**瞬间**：同一瞬间写在不同 Location 必须同解，
	// 而「同一墙钟、不同时区」必须异解。按墙钟比较的实现在这里就会红。
	t.Run("compares instants across timezones", func(t *testing.T) {
		shanghai := time.Date(2026, 1, 15, 15, 0, 0, 0, market.AsiaShanghai)
		require.True(t, shanghai.Equal(asOf), "前提：北京 15:00 == UTC 07:00")

		assert.True(t, KnowledgeTimeVisibleAsOf(shanghai, asOf), "同一瞬间、不同 Location ⇒ 可见")
		assert.True(t, KnowledgeTimeVisibleAsOf(asOf, shanghai), "as_of 换 Location 不影响判定")

		// 同墙钟异时区 = 不同瞬间 ⇒ 不可见（墙钟比较会误判成可见）。
		sameWallClockUTC := time.Date(2026, 1, 15, 15, 0, 0, 0, time.UTC)
		assert.False(t, KnowledgeTimeVisibleAsOf(sameWallClockUTC, shanghai))
	})

	// event_time 只被携带，不参与判定：把 event_time 挪到 as_of 之后，
	// 只要 knowledge_time 已到，判定仍然是「可见」。
	t.Run("event time is not consulted", func(t *testing.T) {
		dtStart, err := NewDualTime(asOf.Add(-48*time.Hour), asOf.Add(-time.Hour))
		require.NoError(t, err)
		dtEnd, err := NewDualTime(asOf.Add(48*time.Hour), asOf.Add(-time.Hour))
		require.NoError(t, err)

		assert.True(t, dtStart.VisibleAsOf(asOf))
		assert.True(t, dtEnd.VisibleAsOf(asOf),
			"event_time 跑到 as_of 之后也不改变判定：可见性只看 knowledge_time")
	})
}

// B 集必须被**明确承认为** as_of，而不是「看起来像」；且不许给它加新列。
// 两条反证腿：① 表名必须出现在豁免/承认表里；② 不得出现在加列语句中。
func TestBSet_RecognisesExistingAsOfAndNeverAddsAColumn(t *testing.T) {
	anchors := BSetAnchors()
	require.Len(t, anchors, 2)
	assert.Equal(t, "market_activity", anchors[0].Table)
	assert.Equal(t, "as_of", anchors[0].Anchor)
	assert.Equal(t, "daily_basic", anchors[0].DataType)
	assert.Equal(t, "quant.macro_series", anchors[1].Table)
	assert.Equal(t, "as_of", anchors[1].Anchor)
	assert.Equal(t, "macro_series", anchors[1].DataType)

	for _, s := range VisibleAtStatements() {
		for _, b := range anchors {
			assert.NotContains(t, s, b.Table, "B 集不许加列（同表两个锚点必漂）：%s", b.Table)
		}
	}
}

// C 集的每条豁免都必须带理由——只列名字等于把「忘了」伪装成「豁免」。
func TestCSet_EveryExemptionCarriesAReason(t *testing.T) {
	require.NotEmpty(t, cSetExemptions)
	for _, e := range cSetExemptions {
		assert.NotEmpty(t, strings.TrimSpace(e.Reason), "%s 的豁免理由不能为空", e.Table)
	}

	exempt := CSetExemptTables()
	assert.Contains(t, exempt, "stock_fundamentals")
	// ⑰（2026-11-10 施工）：`market.index_daily` 归 core，本仓已撤认领
	//（DDL / TableNames / C 集三处同批删除）⇒ 它连「在门外」都不该登记，
	// 否则等于宣称本仓仍对它有可见性口径。
	assert.NotContains(t, exempt, "market.index_daily")
	assert.Contains(t, exempt, "ingest.raw")

	// 三个集合互不重叠：同一张表既在门外又要加列，说明口径自相矛盾。
	for _, c := range exempt {
		for _, a := range ASetTables() {
			assert.NotEqual(t, c, "market."+a)
			assert.NotEqual(t, c, a)
		}
	}
}

// 回填的**第一条破坏验证**（§6.4 禁止的第四档）：任何一条回填都不许
// `SET visible_at = trade_date` 一把梭让门变绿。
func TestBackfill_NeverAssignsVisibleAtFromTradeDateAlone(t *testing.T) {
	bare := regexp.MustCompile(`(?i)SET\s+visible_at\s*=\s*trade_date\b`)
	for _, s := range BackfillStatements() {
		assert.False(t, bare.MatchString(s),
			"禁止 `SET visible_at = trade_date` 一把梭（§6.4 第四档）；原文：%s", s)
	}
}

// 回填必须是防重放 + 可重入的：缺哨兵 = 可被重复执行（Migration 052/054 的教训）。
func TestBackfill_IsSentinelGuardedAndReentrant(t *testing.T) {
	stmts := BackfillStatements()
	require.Len(t, stmts, len(ASetTables()), "A 集每张表都要有一条回填腿")

	names := make(map[string]struct{}, len(stmts))
	for _, s := range stmts {
		assert.Contains(t, s, "INSERT INTO data_migrations", "缺哨兵：%s", s)
		assert.Contains(t, s, "WHERE visible_at IS NULL", "不可重入：%s", s)
		assert.Contains(t, s, "ON CONFLICT (name) DO NOTHING")
		name := sentinelName(s)
		require.NotEmpty(t, name)
		_, dup := names[name]
		assert.False(t, dup, "哨兵名重复：%s", name)
		names[name] = struct{}{}
	}
}

// after_close 的换算必须显式带时区与 15 小时偏移：写成「当日 UTC 零点」
// 等于北京 08:00，比收盘早 7 小时（前视方向，§6.3 原文）。
func TestBackfill_AfterCloseUsesExplicitShanghaiClose(t *testing.T) {
	want := `(trade_date::timestamp + interval '15 hours') AT TIME ZONE 'Asia/Shanghai'`
	for _, s := range BackfillStatements() {
		if !strings.Contains(s, "capital_flow") && !strings.Contains(s, "top_list") &&
			!strings.Contains(s, "limit_up_pool") {
			continue
		}
		assert.Contains(t, s, want, "after_close 必须走显式 15:00 北京换算：%s", s)
	}
}

// 境外行情不许套 A 股收盘时刻：一眼能认出是 global_ohlcv 那条腿。
func TestBackfill_GlobalOHLCVDoesNotUseAShareClose(t *testing.T) {
	for _, s := range BackfillStatements() {
		if !strings.Contains(s, "global_ohlcv") {
			continue
		}
		assert.NotContains(t, s, "15 hours", "global_ohlcv 是境外市场，A 股收盘对它不成立：%s", s)
		assert.Contains(t, s, "ingest_time")
		return
	}
	t.Fatal("global_ohlcv 必须有回填腿")
}

// 建表清单与 DDL 必须互相对账：新增表忘了登记 → 红。
func TestTableNames_MatchCreateStatements(t *testing.T) {
	// 2026-11-12 收编财报写面（+market.stock_fundamentals）与行情面估值
	// （+market.daily_basic）后为 25 张；2026-12-01 ADR-050 合约模型（D-14，
	// +market.contracts / +market.term_structure_points / +market.clause_states）
	// 后为 28 张；同日 D-15 宽度补项（+market.margin_trading / +market.share_unlock /
	// +market.share_pledge / +market.etf_shares）后为 32 张；同日 D-20 隔夜指标
	// （+market.overnight_indicators）后为 33 张；2026-12-06 M0 UniverseSpec
	// （+market.universe_specs）后为 34 张。
	require.Len(t, TableNames(), 34)

	declared := make(map[string]struct{})
	for _, n := range TableNames() {
		declared[n] = struct{}{}
	}

	created := make(map[string]struct{})
	for _, s := range Statements() {
		name := createTableName(s)
		if name == "" {
			continue
		}
		created[name] = struct{}{}
	}

	for name := range created {
		_, ok := declared[name]
		assert.True(t, ok, "DDL 建了 %s 但 TableNames() 没登记", name)
	}
	for name := range declared {
		_, ok := created[name]
		assert.True(t, ok, "TableNames() 声明了 %s 但 DDL 没建", name)
	}
}

// ⑰ 守卫：`market.index_daily` 的 DDL owner 是 core，本仓不建表、不登记。
//
// 这不是「口径偏好」——core 与 data 两套 DDL 形状不同，**先建表者定形**：本仓的
// `CREATE TABLE IF NOT EXISTS market.index_daily` 若在新库先跑，core 的建表会被
// `IF NOT EXISTS` 静默跳过，之后 core 按自己的列集写就会失败。所以这里逐条扫本仓
// statements，任何一条提到该表即红。
func TestIndexDaily_IsNotOwnedByThisRepo(t *testing.T) {
	const table = "market.index_daily"

	for _, n := range TableNames() {
		assert.NotEqual(t, table, n, "⑰：TableNames() 不许登记 %s（owner = core）", table)
	}
	for _, s := range Statements() {
		assert.NotContains(t, s, table, "⑰：本仓 DDL 不许建 %s（先建表者定形，owner = core）", table)
	}
	// 正向对照：本仓仍持有 schema 所有权，防「什么都没扫到」的假绿。
	assert.Contains(t, TableNames(), "market.ohlcv_daily_qfq")
}

// 建表语句必须幂等：空库一次跑完的前提是每条都能重入。
func TestStatements_AreIdempotent(t *testing.T) {
	for _, s := range Statements() {
		upper := strings.ToUpper(s)
		switch {
		case strings.HasPrefix(upper, "CREATE SCHEMA"):
			assert.Contains(t, upper, "IF NOT EXISTS", s)
		case strings.HasPrefix(upper, "CREATE TABLE"):
			assert.Contains(t, upper, "IF NOT EXISTS", s)
		case strings.HasPrefix(upper, "CREATE INDEX"):
			assert.Contains(t, upper, "IF NOT EXISTS", s)
		case strings.HasPrefix(upper, "CREATE UNIQUE INDEX"):
			// 局部唯一索引（如 adjust_baseline_changes 的 bootstrap 唯一）同样是幂等 DDL。
			assert.Contains(t, upper, "IF NOT EXISTS", s)
		case strings.HasPrefix(upper, "ALTER TABLE"):
			assert.Contains(t, upper, "IF EXISTS", s)
			assert.Contains(t, upper, "IF NOT EXISTS", s)
		default:
			t.Fatalf("未分类的语句（新增语句类型必须在本测试里登记判据）：%s", s)
		}
	}
}

// visible_at 不得被塞进建表语句里「顺手加一列」——它必须走独立的加列腿，
// 否则目标侧与今天侧的列会各自长出来、迟早漂。
func TestStatements_DoNotInlineVisibleAtIntoCreateTable(t *testing.T) {
	for _, s := range Statements() {
		if !strings.Contains(strings.ToUpper(s), "CREATE TABLE") {
			continue
		}
		assert.NotContains(t, s, "visible_at", "visible_at 只走 VisibleAtStatements()：%s", s)
	}
}

// 写侧闸门必须能按表名查到分类，且分类结果与三张集合表逐一对上：
// 查不到 = 写面拒收（fail-closed），不是「默认 A 集」。
func TestGateClassFor_ClassifiesEveryRegisteredTable(t *testing.T) {
	for _, table := range ASetTables() {
		c, ok := GateClassFor(table)
		require.True(t, ok, "A 集表 %s 必须可分类", table)
		assert.Equal(t, GateClassA, c)
		// market. / public. 两个位置前缀必须归一到同一档（D4 搬迁不改分类）。
		c, ok = GateClassFor("market." + table)
		require.True(t, ok, "market.%s 必须可分类", table)
		assert.Equal(t, GateClassA, c)
		c, ok = GateClassFor("public." + table)
		require.True(t, ok, "public.%s 必须可分类", table)
		assert.Equal(t, GateClassA, c)
	}

	for _, b := range BSetAnchors() {
		c, ok := GateClassFor(b.Table)
		require.True(t, ok, "B 集表 %s 必须可分类", b.Table)
		assert.Equal(t, GateClassB, c)
	}

	for _, table := range CSetExemptTables() {
		c, ok := GateClassFor(table)
		require.True(t, ok, "C 集表 %s 必须可分类", table)
		assert.Equal(t, GateClassC, c)
	}
}

// 未知表必须返回 false（而不是某个默认档）：写面看到 false 要拒收整批。
func TestGateClassFor_UnknownTableIsFailClosed(t *testing.T) {
	for _, table := range []string{"", "  ", "no_such_table", "public.no_such_table", "quant.no_such_table"} {
		c, ok := GateClassFor(table)
		assert.False(t, ok, "未知表 %q 不许分类成功", table)
		assert.Empty(t, c)
	}
}

// 三集合互斥：一张表属于两档说明 §6.2 的分档自相矛盾，写面会按最后写入者
// 随机选一档（map 构造顺序）。这条测试把「重叠」变成红。
func TestGateClassFor_SetsAreDisjoint(t *testing.T) {
	seen := make(map[string]GateClass)
	record := func(table string, want GateClass) {
		key := canonicalTable(table)
		if got, dup := seen[key]; dup {
			t.Fatalf("表 %s 同时属于 %s 与 %s（三集合必须互斥）", table, got, want)
		}
		seen[key] = want
	}
	for _, table := range ASetTables() {
		record(table, GateClassA)
	}
	for _, b := range BSetAnchors() {
		record(b.Table, GateClassB)
	}
	for _, table := range CSetExemptTables() {
		record(table, GateClassC)
	}
}

func sentinelName(stmt string) string {
	const marker = "WHERE name = '"
	i := strings.Index(stmt, marker)
	if i < 0 {
		return ""
	}
	rest := stmt[i+len(marker):]
	j := strings.Index(rest, "'")
	if j < 0 {
		return ""
	}
	return rest[:j]
}

func createTableName(stmt string) string {
	const marker = "CREATE TABLE IF NOT EXISTS "
	i := strings.Index(stmt, marker)
	if i < 0 {
		return ""
	}
	rest := stmt[i+len(marker):]
	j := strings.IndexAny(rest, " (\n\t")
	if j < 0 {
		return ""
	}
	return rest[:j]
}
