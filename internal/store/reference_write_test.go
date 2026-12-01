package store

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"

	"tellurion-data/internal/ingest"
)

func newReferenceWriterForTest(t *testing.T, prefix string) (*ReferenceWriter, *fakeWriteDB) {
	t.Helper()
	tx := &fakeWriteTx{affected: []int64{1, 1}}
	db := &fakeWriteDB{tx: tx}
	w, err := NewReferenceWriter(db, Options{MarketSchema: prefix})
	if err != nil {
		t.Fatalf("NewReferenceWriter: %v", err)
	}
	return w, db
}

// contracts v0.17.0 / AD-7：`market_cap` 是 `*float64` —— nil（拿不到）必须写
// SQL NULL，显式 0（市值真的是 0）必须原样写 0。把 nil 折成 0 会污染加权计算，
// 把 0 折成 NULL 会抹掉一个真实观测，两者都不允许。
// ADR-0015 的守卫：写面**不**把 0 权重静默折成 NULL，而是拒收。
//
// 语义：`nil` = 源端本期未披露（合法，写 NULL）；非正值（`&0` / 负数）与**非有限值**
// （`NaN` / `±Inf`）= 本仓没有这种观测语义，拒收并指向本条 ADR；正值原样写。
// 任何一处把这条规则改回去（例如恢复 `nullIfZeroFloat` 式折零，或让 `fieldFloatPtr`
// 把 NaN 洗成 nil），本用例都会红。库侧的 `ck_index_constituents_weight` 另有一条
// 真库判据（见 `reference_write_pg_test.go`）。
func TestIndexConstituentWeightInvalidIsRejected(t *testing.T) {
	w, _ := newReferenceWriterForTest(t, "market")
	snapshot := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)

	cases := map[string]float64{
		"zero":     0,
		"negative": -1.5,
		"NaN":      math.NaN(),
		"+Inf":     math.Inf(1),
		"-Inf":     math.Inf(-1),
	}
	for name, weight := range cases {
		bad := weight
		if _, err := w.ReplaceIndexConstituentHistory(context.Background(), "000300.SH", []ingest.ConstituentInterval{
			{IndexCode: "000300.SH", Symbol: "600519.SH", InDate: snapshot, Weight: &bad},
		}); !errors.Is(err, ErrInvalidIndexWeight) {
			t.Fatalf("%s 权重必须拒收（无效值不是观测，未知请传 nil），got %v", name, err)
		}
		if _, err := w.AdvanceIndexConstituents(context.Background(), "000300.SH", snapshot, []ingest.IndexWeightRow{
			{Symbol: "600519.SH", Weight: &bad},
		}); !errors.Is(err, ErrInvalidIndexWeight) {
			t.Fatalf("advance 路径同样必须拒收 %s 权重，got %v", name, err)
		}
	}

	// nil → SQL NULL；非零 → 原值（这两条是「各自表达，不互相冒充」的正面判据）。
	if got := nullIfNilFloat(nil); got != nil {
		t.Fatalf("nil 权重必须写 SQL NULL，got %v", got)
	}
	if got := nullIfNilFloat(weightPtr(2.5)); got != 2.5 {
		t.Fatalf("非零权重必须原样写入，got %v", got)
	}
	// 绑定层本身也不许折零：拒收发生在校验阶段，但若有人把折叠加回
	// `nullIfNilFloat`（旧 `nullIfZeroFloat` 的形状），这里必须红。
	if got := nullIfNilFloat(weightPtr(0)); got != 0.0 {
		t.Fatalf("0 权重必须原样进绑定层（拒收由 checkIndexWeight 负责），got %v", got)
	}
}

// weightPtr 造一个「源端明确给出」的权重。
func weightPtr(v float64) *float64 { return &v }

func TestReferenceWriter_UpsertStocksDistinguishesNilAndZeroMarketCap(t *testing.T) {
	w, db := newReferenceWriterForTest(t, "market")
	delist := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	zeroCap := 0.0
	stocks := []market.Stock{
		{Symbol: "000001.SZ", Name: "平安银行", Exchange: "SZSE", Industry: "银行", MarketCap: nil,
			ListDate: time.Date(1991, 4, 3, 0, 0, 0, 0, time.UTC), DelistDate: &delist, Status: "active"},
		{Symbol: "600001.SH", Name: "退市票", Exchange: "SSE", MarketCap: &zeroCap, Status: ""},
	}

	written, err := w.UpsertStocks(context.Background(), stocks)
	if err != nil {
		t.Fatalf("UpsertStocks: %v", err)
	}
	if written != 2 {
		t.Fatalf("written = %d, want 2", written)
	}
	if db.beginCalls != 1 || !db.tx.committed || db.tx.rolledBack {
		t.Fatalf("tx state: begin=%d committed=%t rolledBack=%t", db.beginCalls, db.tx.committed, db.tx.rolledBack)
	}
	if len(db.tx.execs) != 2 {
		t.Fatalf("execs = %d, want 2", len(db.tx.execs))
	}
	if !strings.Contains(db.tx.execs[0], "market.stocks") {
		t.Fatalf("sql does not target market.stocks: %s", db.tx.execs[0])
	}
	// industry 有值、market_cap nil → NULL、list_date / delist_date 有值、status 保持。
	args := db.tx.args[0]
	if args[2] != "SZSE" {
		t.Fatalf("exchange arg = %v", args[2])
	}
	if args[4] != nil {
		t.Fatalf("nil market_cap must become SQL NULL, got %v", args[4])
	}
	if args[5] == nil {
		t.Fatalf("list_date must be preserved")
	}
	if args[6] == nil || args[6].(time.Time).Format("2006-01-02") != "2020-01-01" {
		t.Fatalf("delist_date arg = %v, want 2020-01-01", args[6])
	}
	if args[7] != "active" {
		t.Fatalf("status arg = %v, want active", args[7])
	}
	// 第二行：industry 空 → NULL；market_cap 显式 0 **原样写 0**（不是 NULL）；
	// status 空 → active；list_date / delist_date 缺失 → NULL。
	second := db.tx.args[1]
	if second[3] != nil {
		t.Fatalf("empty industry must become NULL, got %v", second[3])
	}
	if second[4] != 0.0 {
		t.Fatalf("explicit zero market_cap must stay 0 (not NULL), got %v", second[4])
	}
	if second[6] != nil {
		t.Fatalf("nil delist_date must become NULL, got %v", second[6])
	}
	if second[7] != "active" {
		t.Fatalf("empty status must default to active, got %v", second[7])
	}
	if second[5] != nil {
		t.Fatalf("zero list_date must become NULL, got %v", second[5])
	}
}

func TestReferenceWriter_UpsertStocksEmptyInputIsNoop(t *testing.T) {
	w, db := newReferenceWriterForTest(t, "")

	written, err := w.UpsertStocks(context.Background(), nil)
	if err != nil {
		t.Fatalf("UpsertStocks: %v", err)
	}
	if written != 0 {
		t.Fatalf("written = %d, want 0", written)
	}
	if db.beginCalls != 0 {
		t.Fatalf("empty batch must not open a transaction (begin=%d)", db.beginCalls)
	}
}

func TestReferenceWriter_UpsertTradingDaysDefaultsExchange(t *testing.T) {
	w, db := newReferenceWriterForTest(t, "market")
	days := []TradingDay{
		{Date: time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), IsTradingDay: false},
	}

	written, err := w.UpsertTradingDays(context.Background(), days)
	if err != nil {
		t.Fatalf("UpsertTradingDays: %v", err)
	}
	if written != 1 {
		t.Fatalf("written = %d, want 1", written)
	}
	if !strings.Contains(db.tx.execs[0], "market.trading_calendar") {
		t.Fatalf("sql does not target market.trading_calendar: %s", db.tx.execs[0])
	}
	if got := db.tx.args[0][1]; got != "SSE" {
		t.Fatalf("exchange arg = %v, want SSE", got)
	}
	if got := db.tx.args[0][2]; got != false {
		t.Fatalf("is_trading_day arg = %v, want false", got)
	}
}

// 单交易所假设：一批里混多个交易所必须拒写，且不开事务。
func TestReferenceWriter_UpsertTradingDaysRejectsMixedExchanges(t *testing.T) {
	w, db := newReferenceWriterForTest(t, "market")
	days := []TradingDay{
		{Date: time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), Exchange: "SSE", IsTradingDay: false},
		{Date: time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC), Exchange: "SZSE", IsTradingDay: true},
	}

	_, err := w.UpsertTradingDays(context.Background(), days)
	if !errors.Is(err, ErrMixedTradingExchanges) {
		t.Fatalf("err = %v, want ErrMixedTradingExchanges", err)
	}
	if db.beginCalls != 0 || len(db.tx.execs) != 0 {
		t.Fatalf("mixed batch must fail before opening a transaction (begin=%d execs=%d)", db.beginCalls, len(db.tx.execs))
	}
}

// 空串/大小写差异归一后仍是同一交易所，不属于混批。
func TestReferenceWriter_UpsertTradingDaysNormalizesExchange(t *testing.T) {
	w, db := newReferenceWriterForTest(t, "market")
	days := []TradingDay{
		{Date: time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), Exchange: " sse "},
		{Date: time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC), Exchange: "", IsTradingDay: true},
	}

	if _, err := w.UpsertTradingDays(context.Background(), days); err != nil {
		t.Fatalf("UpsertTradingDays: %v", err)
	}
	for i, execArgs := range db.tx.args {
		if got := execArgs[1]; got != "SSE" {
			t.Fatalf("args[%d] exchange = %v, want SSE", i, got)
		}
	}
}

// 历史整段替换：先删该指数的**全部**行（不带 out_date 过滤），再整批插入区间行。
// 断言的是「删了谁、插了什么」——只删 open 行会留下上一轮已不存在的旧区间。
func TestReferenceWriter_ReplaceIndexConstituentHistoryClearsIndexThenInsertsIntervals(t *testing.T) {
	w, db := newReferenceWriterForTest(t, "market")
	start := time.Date(2021, 1, 29, 0, 0, 0, 0, time.UTC)
	end := time.Date(2021, 7, 30, 0, 0, 0, 0, time.UTC)
	rows := []ingest.ConstituentInterval{
		{IndexCode: "000300.SH", Symbol: "600519.SH", InDate: start, Weight: weightPtr(3.1)},
		{IndexCode: "000300.SH", Symbol: "000001.SZ", InDate: start, OutDate: &end, Weight: weightPtr(1.0)},
		{IndexCode: "000300.SH", Symbol: "600000.SH", InDate: end, Weight: weightPtr(2.0)},
	}

	written, err := w.ReplaceIndexConstituentHistory(context.Background(), "000300.SH", rows)
	if err != nil {
		t.Fatalf("ReplaceIndexConstituentHistory: %v", err)
	}
	if written != 3 {
		t.Fatalf("written = %d, want 3", written)
	}
	if !db.tx.committed || db.tx.rolledBack {
		t.Fatalf("tx state: committed=%t rolledBack=%t", db.tx.committed, db.tx.rolledBack)
	}
	if len(db.tx.execs) != 4 {
		t.Fatalf("execs = %d, want 1 delete + 3 inserts: %v", len(db.tx.execs), db.tx.execs)
	}

	if !strings.Contains(db.tx.execs[0], "DELETE FROM market.index_constituents") {
		t.Fatalf("execs[0] is not the history delete: %s", db.tx.execs[0])
	}
	if strings.Contains(db.tx.execs[0], "out_date IS NULL") {
		t.Fatalf("history delete must clear the whole index, not only open rows: %s", db.tx.execs[0])
	}
	if db.tx.args[0][0] != "000300.SH" {
		t.Fatalf("delete index_code = %v", db.tx.args[0][0])
	}

	for i := 1; i < 4; i++ {
		if !strings.Contains(db.tx.execs[i], "INSERT INTO market.index_constituents") {
			t.Fatalf("execs[%d] is not the interval insert: %s", i, db.tx.execs[i])
		}
	}
	// 闭区间行必须带 out_date；开放行 out_date 为 NULL。
	if got := db.tx.args[2][3]; got == nil {
		t.Fatalf("closed interval out_date = nil, want %s", end.Format("2006-01-02"))
	} else if formatted := got.(time.Time).Format("2006-01-02"); formatted != "2021-07-30" {
		t.Fatalf("closed interval out_date = %s, want 2021-07-30", formatted)
	}
	if got := db.tx.args[3][3]; got != nil {
		t.Fatalf("open interval out_date = %v, want NULL", got)
	}
}

// 历史替换的入参校验：整批拒写、且不开事务（半批落库会让区间集不完整）。
func TestReferenceWriter_ReplaceIndexConstituentHistoryValidatesRows(t *testing.T) {
	w, db := newReferenceWriterForTest(t, "market")
	snapshot := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	zeroDay := time.Time{}

	if _, err := w.ReplaceIndexConstituentHistory(context.Background(), "000300.SH", nil); err == nil {
		t.Fatal("empty rows must fail: 整段替换不能把该指数清空")
	}
	if _, err := w.ReplaceIndexConstituentHistory(context.Background(), "", []ingest.ConstituentInterval{
		{IndexCode: "000300.SH", Symbol: "600519.SH", InDate: snapshot},
	}); err == nil {
		t.Fatal("empty index_code must fail")
	}

	for name, tc := range map[string]struct {
		code string
		row  ingest.ConstituentInterval
	}{
		"index mismatch": {"000300.SH", ingest.ConstituentInterval{IndexCode: "000905.SH", Symbol: "600519.SH", InDate: snapshot}},
		"empty symbol":   {"000300.SH", ingest.ConstituentInterval{IndexCode: "000300.SH", InDate: snapshot}},
		"zero in_date":   {"000300.SH", ingest.ConstituentInterval{IndexCode: "000300.SH", Symbol: "600519.SH"}},
		"out before in": {"000300.SH", ingest.ConstituentInterval{IndexCode: "000300.SH", Symbol: "600519.SH",
			InDate: snapshot, OutDate: &snapshot}},
		// 指针非 nil 但零时刻不是合法调出日：零值不许当「缺失」蒙过去（AD-11）。
		"zero out_date": {"000300.SH", ingest.ConstituentInterval{IndexCode: "000300.SH", Symbol: "600519.SH",
			InDate: snapshot, OutDate: &zeroDay}},
		// 0 权重不是观测（ADR-0015）：写面拒收，不静默折 NULL。
		"zero weight": {"000300.SH", ingest.ConstituentInterval{IndexCode: "000300.SH", Symbol: "600519.SH",
			InDate: snapshot, Weight: weightPtr(0)}},
	} {
		if _, err := w.ReplaceIndexConstituentHistory(context.Background(), tc.code, []ingest.ConstituentInterval{tc.row}); err == nil {
			t.Fatalf("%s: want error, got nil", name)
		}
	}
	if db.beginCalls != 0 {
		t.Fatalf("invalid rows must fail before opening a transaction (begin=%d)", db.beginCalls)
	}
}

// 增量推进：一条 UPDATE 关闭缺席票、逐票 INSERT 新进票、存量走权重 UPDATE。
func TestReferenceWriter_AdvanceIndexConstituentsClosesInsertsAndUpdatesWeights(t *testing.T) {
	w, db := newReferenceWriterForTest(t, "market")
	snapshot := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	// exec0=关闭 2 行；exec1=插入 1；exec2=插入 0 ⇒ 退化为权重更新 1；exec4=插入 1。
	db.tx.affected = []int64{2, 1, 0, 1, 1}

	rows := []ingest.IndexWeightRow{
		{Symbol: "600519.SH", Weight: weightPtr(3.2)},
		{Symbol: "000001.SZ", Weight: weightPtr(1.1)},
		{Symbol: "600000.SH", Weight: weightPtr(2.0)},
	}
	written, err := w.AdvanceIndexConstituents(context.Background(), "000300.SH", snapshot, rows)
	if err != nil {
		t.Fatalf("AdvanceIndexConstituents: %v", err)
	}
	if written != 5 {
		t.Fatalf("written = %d, want 2 closed + 2 inserted + 1 updated = 5", written)
	}
	if len(db.tx.execs) != 5 {
		t.Fatalf("execs = %d, want 1 close + 3 inserts + 1 weight update: %v", len(db.tx.execs), db.tx.execs)
	}

	closeSQL := db.tx.execs[0]
	if !strings.Contains(closeSQL, "UPDATE market.index_constituents SET out_date") {
		t.Fatalf("execs[0] is not the close update: %s", closeSQL)
	}
	if !strings.Contains(closeSQL, "out_date IS NULL") || !strings.Contains(closeSQL, "symbol <> ALL($3::text[])") {
		t.Fatalf("close must only touch open rows and only removed symbols: %s", closeSQL)
	}
	if got := db.tx.args[0][1].(time.Time).Format("2006-01-02"); got != "2026-11-30" {
		t.Fatalf("close out_date = %s, want snapshot date", got)
	}
	if got := db.tx.args[0][2].([]string); len(got) != 3 || got[0] != "600519.SH" {
		t.Fatalf("close symbols = %v", got)
	}

	if !strings.Contains(db.tx.execs[3], "UPDATE market.index_constituents SET weight") {
		t.Fatalf("execs[3] is not the weight update (insert affected 0): %s", db.tx.execs[3])
	}
}

// 增量推进的入参校验：空指数、零快照日、空 symbol 全部拒写且不开事务。
func TestReferenceWriter_AdvanceIndexConstituentsValidatesInput(t *testing.T) {
	w, db := newReferenceWriterForTest(t, "market")
	snapshot := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	row := ingest.IndexWeightRow{Symbol: "600519.SH"}

	if _, err := w.AdvanceIndexConstituents(context.Background(), "", snapshot, []ingest.IndexWeightRow{row}); err == nil {
		t.Fatal("empty index_code must fail")
	}
	if _, err := w.AdvanceIndexConstituents(context.Background(), "000300.SH", time.Time{}, []ingest.IndexWeightRow{row}); err == nil {
		t.Fatal("zero snapshot must fail")
	}
	if _, err := w.AdvanceIndexConstituents(context.Background(), "000300.SH", snapshot, nil); err == nil {
		t.Fatal("empty rows must fail")
	}
	if _, err := w.AdvanceIndexConstituents(context.Background(), "000300.SH", snapshot,
		[]ingest.IndexWeightRow{{}}); err == nil {
		t.Fatal("empty symbol must fail")
	}
	if db.beginCalls != 0 {
		t.Fatalf("invalid input must fail before opening a transaction (begin=%d)", db.beginCalls)
	}
}
