package syncjob

// 差分规则的 fixture 测试：不依赖配额与真源，钉住「相邻快照 → in_date/out_date」
// 的每一条语义（进入、调出、留在池内、调出后再进入、权重取最后一次观测）。

import (
	"testing"
	"time"

	"tellurion-data/internal/ingest"
)

func snapshotAt(day time.Time, symbols ...string) ingest.IndexWeightSnapshot {
	rows := make([]ingest.IndexWeightRow, 0, len(symbols))
	for _, symbol := range symbols {
		rows = append(rows, ingest.IndexWeightRow{Symbol: symbol})
	}
	return ingest.IndexWeightSnapshot{TradeDate: day, Rows: rows}
}

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

// outDateIs 判定区间行的调出日（contracts v0.17.0：`OutDate` 是 `*time.Time`）。
//
// nil = 仍在指数内，与「调出于某日」必须是两件事：拿 nil 去 .Equal 会 panic，
// 拿零时刻顶替则会把当前成分读成一万年前就调出了（AD-11）。
func outDateIs(got *time.Time, want time.Time) bool {
	return got != nil && got.Equal(want)
}

// outDateIsOpen 判定开放区间：仍在指数内 ⇒ OutDate 为 nil。
func outDateIsOpen(got *time.Time) bool { return got == nil }

func rowsBySymbol(rows []ingest.ConstituentInterval) map[string]ingest.ConstituentInterval {
	out := make(map[string]ingest.ConstituentInterval, len(rows))
	for _, row := range rows {
		out[row.Symbol] = row
	}
	return out
}

// 进入/调出/留存三条基本语义。
func TestDeriveIndexConstituentIntervals_BasicIntervals(t *testing.T) {
	first, second, third := day("2021-01-29"), day("2021-02-26"), day("2021-03-31")
	rows, err := DeriveIndexConstituentIntervals("000300.SH", []ingest.IndexWeightSnapshot{
		snapshotAt(first, "600519.SH", "000001.SZ"),
		snapshotAt(second, "600519.SH", "600000.SH"),
		snapshotAt(third, "600000.SH"),
	})
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	bySymbol := rowsBySymbol(rows)

	if got := bySymbol["600519.SH"]; !got.InDate.Equal(first) || !outDateIs(got.OutDate, third) {
		t.Fatalf("600519.SH = %+v, want [%s, %s)", got, first, third)
	}
	if got := bySymbol["000001.SZ"]; !got.InDate.Equal(first) || !outDateIs(got.OutDate, second) {
		t.Fatalf("000001.SZ = %+v, want [%s, %s)", got, first, second)
	}
	if got := bySymbol["600000.SH"]; !got.InDate.Equal(second) || !outDateIsOpen(got.OutDate) {
		t.Fatalf("600000.SH = %+v, want open interval from %s", got, second)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3 intervals", len(rows))
	}
	for _, row := range rows {
		if row.IndexCode != "000300.SH" {
			t.Fatalf("%s index_code = %q", row.Symbol, row.IndexCode)
		}
	}
}

// 调出后再进入必须是两个区间（同一 symbol 两行），不能把中间空档吞掉。
func TestDeriveIndexConstituentIntervals_ReentryProducesTwoIntervals(t *testing.T) {
	first, second, third := day("2021-01-29"), day("2021-02-26"), day("2021-03-31")
	rows, err := DeriveIndexConstituentIntervals("000300.SH", []ingest.IndexWeightSnapshot{
		snapshotAt(first, "600519.SH"),
		snapshotAt(second, "000001.SZ"),
		snapshotAt(third, "600519.SH"),
	})
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	var intervals []ingest.ConstituentInterval
	for _, row := range rows {
		if row.Symbol == "600519.SH" {
			intervals = append(intervals, row)
		}
	}
	if len(intervals) != 2 {
		t.Fatalf("600519.SH intervals = %d (%+v), want 2", len(intervals), intervals)
	}
	if !intervals[0].InDate.Equal(first) || !outDateIs(intervals[0].OutDate, second) {
		t.Fatalf("first interval = %+v", intervals[0])
	}
	if !intervals[1].InDate.Equal(third) || !outDateIsOpen(intervals[1].OutDate) {
		t.Fatalf("second interval = %+v", intervals[1])
	}
}

// 权重取区间内最后一次非空观测：中间期缺权重时不把已有值擦成 0。
// 权重取区间内最后一次**已披露**的观测：中间期未披露（nil）时不把已有值擦掉，
// 也不把 nil 当成 0（ADR-0015：nil = 源端没给，0 = 源端给了 0）。
func TestDeriveIndexConstituentIntervals_KeepsLatestDisclosedWeight(t *testing.T) {
	first, second := day("2021-01-29"), day("2021-02-26")
	rows, err := DeriveIndexConstituentIntervals("000300.SH", []ingest.IndexWeightSnapshot{
		{TradeDate: first, Rows: []ingest.IndexWeightRow{
			{Symbol: "600519.SH", Weight: floatPtr(3.1)},
		}},
		{TradeDate: second, Rows: []ingest.IndexWeightRow{
			{Symbol: "600519.SH"},
		}},
	})
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	got := rowsBySymbol(rows)["600519.SH"]
	if got.Weight == nil || *got.Weight != 3.1 {
		t.Fatalf("weight = %v, want 3.1 (未披露的一期不得擦掉已披露的权重)", got.Weight)
	}
}

// 源端明确给出的 0 必须原样带到写面（由写面拒收），不在差分层折成 nil。
func TestDeriveIndexConstituentIntervals_PassesExplicitZeroWeightThrough(t *testing.T) {
	spot := day("2021-01-29")
	rows, err := DeriveIndexConstituentIntervals("000300.SH", []ingest.IndexWeightSnapshot{
		{TradeDate: spot, Rows: []ingest.IndexWeightRow{{Symbol: "600519.SH", Weight: floatPtr(0)}}},
	})
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	got := rowsBySymbol(rows)["600519.SH"]
	if got.Weight == nil || *got.Weight != 0 {
		t.Fatalf("weight = %v, want explicit 0 原样下传（写面负责拒收）", got.Weight)
	}
}

// floatPtr 造一个「源端明确给出」的权重。
func floatPtr(v float64) *float64 { return &v }

// 输入乱序要按快照日重排：区间边界不能依赖调用方传入顺序。
func TestDeriveIndexConstituentIntervals_SortsSnapshotsByDate(t *testing.T) {
	first, second := day("2021-01-29"), day("2021-02-26")
	rows, err := DeriveIndexConstituentIntervals("000300.SH", []ingest.IndexWeightSnapshot{
		snapshotAt(second, "600000.SH"),
		snapshotAt(first, "600519.SH"),
	})
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	bySymbol := rowsBySymbol(rows)
	if got := bySymbol["600519.SH"]; !got.InDate.Equal(first) || !outDateIs(got.OutDate, second) {
		t.Fatalf("600519.SH = %+v, want [%s, %s)", got, first, second)
	}
	if got := bySymbol["600000.SH"]; !got.InDate.Equal(second) || !outDateIsOpen(got.OutDate) {
		t.Fatalf("600000.SH = %+v", got)
	}
}

// 空输入 / 重复期日 / 空快照都必须拒——它们会让区间语义无声失真。
func TestDeriveIndexConstituentIntervals_RejectsAmbiguousInput(t *testing.T) {
	first := day("2021-01-29")
	cases := map[string]struct {
		code      string
		snapshots []ingest.IndexWeightSnapshot
	}{
		"empty code":      {"", []ingest.IndexWeightSnapshot{snapshotAt(first, "600519.SH")}},
		"no snapshots":    {"000300.SH", nil},
		"duplicate date":  {"000300.SH", []ingest.IndexWeightSnapshot{snapshotAt(first, "600519.SH"), snapshotAt(first, "000001.SZ")}},
		"empty snapshot":  {"000300.SH", []ingest.IndexWeightSnapshot{{TradeDate: first}}},
		"zero trade date": {"000300.SH", []ingest.IndexWeightSnapshot{{Rows: []ingest.IndexWeightRow{{Symbol: "600519.SH"}}}}},
	}
	for name, tc := range cases {
		if _, err := DeriveIndexConstituentIntervals(tc.code, tc.snapshots); err == nil {
			t.Fatalf("%s: want error, got nil", name)
		}
	}
}
