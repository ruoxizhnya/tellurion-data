package schema

import (
	"errors"
	"strings"
	"time"
)

// 本文件是 `docs/db-schema.md` §6.2 那条「三个集合」的代码化版本。
//
// 三个集合不是「所有表都加一列」的糊法，判据是**在册声明**
// （15 个 wire `data_type`，18 条声明）而不是 `NewTableMapper()` 的 13 张表：
// 两者不相等，差 `macro_series` 与 `daily_basic`，而那正是覆盖面最容易漏的
// 两个位置（§6.2 原文）。

// A 集：加 `visible_at` 列（12 张）。它们经 connector → Normalizer →
// BulkInsert 落库，且表里没有语义等价的现成列。
var aSetTables = []string{
	"ohlcv_daily_qfq",
	"ohlcv_minute",
	"realtime_quote",
	"capital_flow",
	"sectors",
	"stock_sector_map",
	"top_list",
	"limit_up_pool",
	"announcements",
	"news",
	"hot_search",
	"global_ohlcv",
}

// B 集：不加列，**明确承认现成列**（2 张）。`as_of` 就是这两条声明给的
// 可见锚点，再建一列 = 同表两个锚点、读方各挑一个。
//
// ⚠️ 这两张表**不走 BulkInsert**（写者在 core 的 daily_basic / macro 同步腿），
// 挂在写入闸门上的判据拦不到它们 —— 覆盖面限制是 §6.2 点名的第一条，
// 由 `docs/db-schema.md` §6.6 ③ 要求「每条都要有测试或显式豁免」。
var bSetTables = []struct {
	Table string
	// Anchor 是承载可见时刻的现成列。
	Anchor string
	// DataType 是 wire 字面值（不是 Go 标识符）。
	DataType string
}{
	{Table: "market_activity", Anchor: "as_of", DataType: "daily_basic"},
	{Table: "quant.macro_series", Anchor: "as_of", DataType: "macro_series"},
}

// cSetExemptions 是「明确在门外」的登记表（§6.2 C 集）。
//
// 每条都必须写明**为什么**——只列名字等于把「忘了」伪装成「豁免」。
var cSetExemptions = []struct {
	Table  string
	Reason string
}{
	{"stock_fundamentals", "已有生成列 available_date = COALESCE(ann_date, trade_date)，判据走 ann_date（见 §6.3 单列条）；再建 visible_at 会让同表两个锚点漂移"},
	{"trading_calendar", "是 calendar_hash 的输入，不是观测数据流"},
	{"stocks", "参考数据，无「何时可见」语义"},
	{"index_constituents", "前视风险在成分变更时点，归 resolve 的 as_of 语义"},
	{"daily_basic", "行情面估值截面：PIT 判据是 trade_date（收盘后可见），不是公告日；表无 visible_at 列，写面走参考数据腿（ADR-0012 追加节）"},
	{"dividends", "公司行为事件，可见性由公告侧承担"},
	{"splits", "公司行为事件，同上"},
	{"ingest.raw", "原始归档，按 content_hash + fetched_at 寻址"},
	{"ingest.sync_jobs", "作业状态，不是数据"},
	{"ingest.sync_schedules", "调度配置，不是数据"},
	{"ingest.data_migrations", "迁移留痕，不是数据"},
	{"universe_specs", "研究协议登记元数据，不是观测数据流；写面走专用不可变登记端口，不走 BulkInsert"},
}

// ASetTables 返回 A 集表名（拷贝，防调用方改动）。
func ASetTables() []string {
	out := make([]string, len(aSetTables))
	copy(out, aSetTables)
	return out
}

// BSetAnchors 返回 B 集的 (表, 现成锚点列, wire data_type)。
func BSetAnchors() []struct {
	Table    string
	Anchor   string
	DataType string
} {
	out := make([]struct {
		Table    string
		Anchor   string
		DataType string
	}, len(bSetTables))
	for i, b := range bSetTables {
		out[i].Table, out[i].Anchor, out[i].DataType = b.Table, b.Anchor, b.DataType
	}
	return out
}

// CSetExemptTables 返回明确在门外的表名（拷贝）。
func CSetExemptTables() []string {
	out := make([]string, 0, len(cSetExemptions))
	for _, e := range cSetExemptions {
		out = append(out, e.Table)
	}
	return out
}

// GateClass 是写侧闸门对一张表的分类（§6.2 三集合）。
//
// 它回答的唯一问题是「这张表能不能经 BulkInsert 写、写完 visible_at 落在
// 哪一列」，**不是**「这张表归谁建」。未知表一律 fail-closed（GateClassFor
// 返回 false），因为「没登记」与「门口放行」必须是两个结果。
type GateClass string

const (
	// GateClassA 是加 `visible_at` 列的 12 张：写入必须显式带可见时刻。
	GateClassA GateClass = "A"
	// GateClassB 是承认现成 `as_of` 的 2 张：**不走 BulkInsert**，
	// 由各自的同步腿写；写面见到它必须拒绝，而不是猜一列去塞。
	GateClassB GateClass = "B"
	// GateClassC 是明确在门外的表：既不加列，也不许走 BulkInsert。
	GateClassC GateClass = "C"
)

// gateClassByTable 由三张集合表构造（canonicalTable 归一化后做键）。
var gateClassByTable = func() map[string]GateClass {
	m := make(map[string]GateClass, len(aSetTables)+len(bSetTables)+len(cSetExemptions))
	for _, t := range aSetTables {
		m[canonicalTable(t)] = GateClassA
	}
	for _, b := range bSetTables {
		m[canonicalTable(b.Table)] = GateClassB
	}
	for _, e := range cSetExemptions {
		m[canonicalTable(e.Table)] = GateClassC
	}
	return m
}()

// GateClassFor 返回表的闸门分类。
//
// 容忍今天与目标两侧的 schema 前缀（`market.` / `public.`）：同一张
// `ohlcv_daily_qfq` 在 D4 物理搬迁前住在 `public`，搬后住在 `market`，
// 分类不该随位置变化。其它前缀（`quant.` / `ingest.`）是表名的一部分，
// 原样参与匹配。
//
// 未知表返回 `("", false)`——调用方必须把 false 当拒收，不许当默认档。
func GateClassFor(table string) (GateClass, bool) {
	c, ok := gateClassByTable[canonicalTable(table)]
	return c, ok
}

// canonicalTable 只剥「今天/目标」两个位置前缀，不剥业务 schema：
// `quant.macro_series` 不是 `market.macro_series` 的同表异位。
func canonicalTable(table string) string {
	t := strings.ToLower(strings.TrimSpace(table))
	for _, p := range []string{"market.", "public."} {
		if strings.HasPrefix(t, p) {
			return strings.TrimPrefix(t, p)
		}
	}
	return t
}

// ─── 双时点（I-V23.P1 / ADR-049） ──────────────────────────────
//
// 每个数据点在 schema 层同时携带两条时间轴：
//   - `EventTime`：事实发生时间（日线 `trade_date`、分钟 `ts`、公告 `ann_time`、
//     宏观观测期…）；
//   - `KnowledgeTime`：可知时间 —— **就是 `visible_at` 列的口径**，不另建列
//     （同表两个锚点必漂，见 A 集注释与 `docs/db-schema.md` §6.2）。
//
// 「怎么算可见」与「判可见」都在 contracts `domain/market/visibility.go`
// 定义一次（`DailyVisibleAt` / `IntradayVisibleAt` / `OHLCV.VisibleBy`），
// 本文件只把两条轴结构化并给出 data 侧的同一谓词——**不另造一套可见性语义**。

// ErrKnowledgeTimeMissing 是「数据点缺可知时间」的拒收信号。
//
// 未声明的可见性是泄漏，不是「永远可见」：缺 `knowledge_time` 的数据点
// 建不出 `DualTime`，读面也判它不可见（fail-closed）。
var ErrKnowledgeTimeMissing = errors.New("schema: data point has no knowledge_time")

// DualTime 是数据点的双时点。零值不可用（`Usable` 为 false）。
type DualTime struct {
	// EventTime 是事实发生时间。它**只被携带，不参与可见性判定**。
	EventTime time.Time
	// KnowledgeTime 是可知时间（= `visible_at` 列）。
	KnowledgeTime time.Time
}

// NewDualTime 构造双时点。缺 `knowledge_time` ⇒ `ErrKnowledgeTimeMissing`。
//
// `event_time` 允许零值：有些数据点没有可表达的事实发生时刻，它不影响
// 可用性；决定可用性的只有 `knowledge_time`。
func NewDualTime(eventTime, knowledgeTime time.Time) (DualTime, error) {
	if knowledgeTime.IsZero() {
		return DualTime{}, ErrKnowledgeTimeMissing
	}
	return DualTime{EventTime: eventTime, KnowledgeTime: knowledgeTime}, nil
}

// Usable 报告该数据点能不能被当作可用数据：只有 `knowledge_time` 非零才可用。
func (d DualTime) Usable() bool { return !d.KnowledgeTime.IsZero() }

// VisibleAsOf 是 PIT 判定：`knowledge_time <= as_of` 才可见。
//
// 它只转发到 `KnowledgeTimeVisibleAsOf`，**不读 `event_time`**：日线在 as_of
// 之前发生、却在 as_of 之后才入库的行必须被挡下（这正是前视函数的方向）。
func (d DualTime) VisibleAsOf(asOf time.Time) bool {
	return KnowledgeTimeVisibleAsOf(d.KnowledgeTime, asOf)
}

// KnowledgeTimeVisibleAsOf 是 data 侧唯一的 PIT 谓词。
//
// 口径与 contracts `market.OHLCV.VisibleBy` 同式（`TestPITSemantics` 用真值表
// 逐点对账）：零值 `knowledge_time` 恒不可见；`as_of` 零值同样恒不可见
// （不猜「现在」，宽默认值等于把未知当成可见）。比较的是**瞬间**而不是墙钟，
// 因此带任意 Location 的时刻都等价于 UTC 下的同一时刻。
func KnowledgeTimeVisibleAsOf(knowledge, asOf time.Time) bool {
	if knowledge.IsZero() {
		return false
	}
	return !knowledge.After(asOf)
}

// VisibleAtStatements 返回 A 集 12 张表的加列语句（§6.5 D1）。
//
// 两处都加，是刻意的：
//   - `market.<t>` 是**归属目标**（本仓建的 schema）；
//   - `public.<t>` 是**今天的物理位置**（`docs/db-schema.md` §1 注：迁移不是
//     改名，物理搬迁是独立一步）。只在目标侧加列，今天的库仍然没有该列，
//     写入闸门 `GatePoints` 落的 `VisibleAt` 就没有落点。
//
// 列一律**可空、不设默认、不 NOT NULL**（D1 原文）：默认值会把「不知道」
// 伪装成「某个看起来合理的时刻」，而那正是 §6.4 禁止的第四档。
func VisibleAtStatements() []string {
	out := make([]string, 0, len(aSetTables)*2)
	for _, t := range aSetTables {
		out = append(out,
			`ALTER TABLE IF EXISTS `+marketSchema+`.`+t+` ADD COLUMN IF NOT EXISTS visible_at TIMESTAMPTZ`,
			`ALTER TABLE IF EXISTS public.`+t+` ADD COLUMN IF NOT EXISTS visible_at TIMESTAMPTZ`,
		)
	}
	return out
}

// BackfillStatements 返回 D2 的分批回填语句（**不在 `Statements()` 里**）。
//
// 为什么单独一个函数：§6.5 的实测教训是「默认构建的测试曾把一条整表换算真的
// 作用在 392 万行上」。回填腿只允许出现在启动路径或 tagged 集成套件，因此
// 它与建表语句分开返回，调用方显式选择。
//
// 每条都满足：
//   - 哨兵防重放（`data_migrations` + `IF NOT EXISTS (SELECT 1 ...)`），
//     形状照 Migration 052/054；
//   - `WHERE visible_at IS NULL`，本身可重入；
//   - **绝不** `SET visible_at = trade_date` 一把梭（§6.4 禁止的第四档）。
//
// 档位按 §6.3/§6.4：
//   - `after_close` → 交易日 15:00 北京时间（= UTC 07:00，加 `AT TIME ZONE`
//     显式换算，不依赖服务器时区）；
//   - `announcement_day` → 锚点列本身（`ann_time` / `publish_time`）；
//   - `custom` 的 `fetch_time` 一族 → `ingest_time`；
//   - `ohlcv_minute` 的 `bar_period_end` 算不了（要频率 + 周期长度）→
//     `ingest_time` 兜底；
//   - `global_ohlcv` 是境外市场，A 股收盘时刻对它不成立 → `ingest_time`；
//   - `ohlcv_daily_qfq` 没有 `ingest_time` → `created_at`。
//
// `data_migrations` 用**不限定 schema** 的名字：今天的哨兵表在 `public`，
// 物理搬迁后随表走，语句不变。
func BackfillStatements() []string {
	// afterClose 是 §6.3 的收盘口径：交易日 15:00 北京时间。
	const afterClose = `(trade_date::timestamp + interval '15 hours') AT TIME ZONE 'Asia/Shanghai'`

	doc := func(name, table, expr string) string {
		return `DO $$
		BEGIN
			IF NOT EXISTS (SELECT 1 FROM data_migrations WHERE name = '` + name + `') THEN
				UPDATE ` + table + ` SET visible_at = ` + expr + ` WHERE visible_at IS NULL;
				INSERT INTO data_migrations (name) VALUES ('` + name + `') ON CONFLICT (name) DO NOTHING;
			END IF;
		END $$`
	}

	out := make([]string, 0, len(aSetTables))
	out = append(out,
		doc("057a_visible_at_capital_flow", "capital_flow", afterClose),
		doc("057b_visible_at_top_list", "top_list", afterClose),
		doc("057c_visible_at_limit_up_pool", "limit_up_pool", afterClose),
		doc("057d_visible_at_announcements", "announcements", "ann_time"),
		doc("057e_visible_at_news", "news", "publish_time"),
		// fetch_time 一族：观察时刻即可见 ⇒ ingest_time。
		doc("057f_visible_at_realtime_quote", "realtime_quote", "ingest_time"),
		doc("057g_visible_at_sectors", "sectors", "ingest_time"),
		doc("057h_visible_at_stock_sector_map", "stock_sector_map", "ingest_time"),
		doc("057i_visible_at_hot_search", "hot_search", "ingest_time"),
		// bar_period_end 需要频率 + 周期长度，今天算不了 ⇒ 保守兜底。
		doc("057j_visible_at_ohlcv_minute", "ohlcv_minute", "ingest_time"),
		// 境外市场：A 股 15:00 对它不成立。
		doc("057k_visible_at_global_ohlcv", "global_ohlcv", "ingest_time"),
		// 无 ingest_time，用 created_at 顶第一档（列注释须写明它是代理）。
		doc("057l_visible_at_ohlcv_daily_qfq", "ohlcv_daily_qfq", "created_at"),
	)
	return out
}
