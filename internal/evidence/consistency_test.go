package evidence

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func consistencyRow(symbol, date string, payload string) ConsistencyRow {
	return ConsistencyRow{
		Symbol:    symbol,
		TradeDate: date,
		Payload:   json.RawMessage(payload),
	}
}

func consistencyRowAt(symbol, date string, visible time.Time, payload string) ConsistencyRow {
	row := consistencyRow(symbol, date, payload)
	row.VisibleAt = visible
	return row
}

// 全一致：两态内容同 hash（键序不同也一致），报告 mismatch=0。
func TestConsistencyAudit(t *testing.T) {
	lake := []ConsistencyRow{
		consistencyRow("600519.SH", "2026-11-02", `{"open":1,"close":2,"volume":3}`),
		consistencyRow("600519.SH", "2026-11-03", `{"open":2,"close":3,"volume":4}`),
		consistencyRow("000001.SZ", "2026-11-03", `{"open":3,"close":4,"volume":5}`),
	}
	wide := []ConsistencyRow{
		consistencyRow("000001.SZ", "2026-11-03", `{"volume":5,"close":4,"open":3}`),
		consistencyRow("600519.SH", "2026-11-03", `{"close":3,"open":2,"volume":4}`),
		consistencyRow("600519.SH", "2026-11-02", `{"volume":3,"open":1,"close":2}`),
	}

	report, err := AuditConsistency(lake, wide, ConsistencyConfig{Ratio: 1, Seed: 7})
	if err != nil {
		t.Fatalf("全一致不应报错：%v", err)
	}
	if report.MismatchCount() != 0 {
		t.Fatalf("全一致时 mismatch 应为 0，得到 %d", report.MismatchCount())
	}
	if report.TotalKeys != 3 || report.Sampled != 3 {
		t.Fatalf("全量抽检应覆盖 3 个键，得到 total=%d sampled=%d", report.TotalKeys, report.Sampled)
	}
	text := report.Markdown()
	if !strings.Contains(text, "E-V21-2") || !strings.Contains(text, "mismatch=0") {
		t.Fatalf("报告必须含 E-V21-2 与 mismatch=0：\n%s", text)
	}
	if !strings.Contains(text, "抽样比例：1") || !strings.Contains(text, "固定种子：7") {
		t.Fatalf("报告必须记录比例与种子：\n%s", text)
	}
}

// 人为改一行目标态：抽检必须返回不一致错误，且报告点名该标的/日期。
func TestConsistencyAuditDetectsMutatedRow(t *testing.T) {
	lake := []ConsistencyRow{
		consistencyRow("600519.SH", "2026-11-02", `{"open":1,"close":2,"volume":3}`),
		consistencyRow("600519.SH", "2026-11-03", `{"open":2,"close":3,"volume":4}`),
	}
	wide := []ConsistencyRow{
		consistencyRow("600519.SH", "2026-11-02", `{"open":1,"close":2,"volume":3}`),
		consistencyRow("600519.SH", "2026-11-03", `{"open":2,"close":99,"volume":4}`), // 人为改一行
	}

	report, err := AuditConsistency(lake, wide, ConsistencyConfig{Ratio: 1, Seed: 11})
	if !errors.Is(err, ErrConsistencyMismatch) {
		t.Fatalf("改一行后必须返回 ErrConsistencyMismatch，得到 %v", err)
	}
	if report.MismatchCount() != 1 {
		t.Fatalf("应恰好 1 条不一致，得到 %d", report.MismatchCount())
	}
	got := report.Mismatches[0]
	if got.Symbol != "600519.SH" || got.TradeDate != "2026-11-03" {
		t.Fatalf("不一致记录必须点名标的/日期，得到 %+v", got)
	}
	if got.LakeHash == "" || got.WideHash == "" || got.LakeHash == got.WideHash {
		t.Fatalf("不一致记录必须带两侧不同 hash，得到 %+v", got)
	}
	if !strings.Contains(report.Markdown(), "| 600519.SH | 2026-11-03 |") {
		t.Fatalf("报告表格必须记录该标的/日期：\n%s", report.Markdown())
	}
}

// 缺一侧不是「一致」：键只在湖里出现时必须报 missing_on_wide。
func TestConsistencyAuditTreatsMissingSideAsMismatch(t *testing.T) {
	lake := []ConsistencyRow{
		consistencyRow("600519.SH", "2026-11-02", `{"close":2}`),
		consistencyRow("000001.SZ", "2026-11-02", `{"close":3}`),
	}
	wide := []ConsistencyRow{
		consistencyRow("600519.SH", "2026-11-02", `{"close":2}`),
	}
	report, err := AuditConsistency(lake, wide, ConsistencyConfig{Ratio: 1, Seed: 1})
	if !errors.Is(err, ErrConsistencyMismatch) {
		t.Fatalf("缺一侧必须报错，得到 %v", err)
	}
	if len(report.Mismatches) != 1 || report.Mismatches[0].Reason != "missing_on_wide" {
		t.Fatalf("应报 missing_on_wide，得到 %+v", report.Mismatches)
	}
}

// 同键重复：这一态对同一天有两个说法，抽检无从判定，必须拒绝而不是挑一行。
func TestConsistencyAuditRejectsDuplicateKeys(t *testing.T) {
	lake := []ConsistencyRow{
		consistencyRow("600519.SH", "2026-11-02", `{"close":2}`),
		consistencyRow("600519.SH", "2026-11-02", `{"close":3}`),
	}
	_, err := AuditConsistency(lake, nil, ConsistencyConfig{Ratio: 1, Seed: 1})
	if !errors.Is(err, ErrConsistencyInput) {
		t.Fatalf("同键重复必须报 ErrConsistencyInput，得到 %v", err)
	}
}

// 抽样确定性：同一 seed 下，输入顺序打乱不改变抽到的键；样本数由 ceil(ratio*N) 决定。
func TestConsistencySamplingIsDeterministic(t *testing.T) {
	dates := []string{"2026-11-02", "2026-11-03", "2026-11-04", "2026-11-05", "2026-11-06",
		"2026-11-09", "2026-11-10", "2026-11-11", "2026-11-12", "2026-11-13"}
	var lake, wide []ConsistencyRow
	for i, d := range dates {
		payload := string(rune('a'+i)) + `-content`
		lake = append(lake, consistencyRow("600519.SH", d, `{"v":"`+payload+`"}`))
		// 宽表全部故意不同，这样 report.Mismatches 就是「抽中的键」。
		wide = append(wide, consistencyRow("600519.SH", d, `{"v":"wide-`+payload+`"}`))
	}
	first, err := AuditConsistency(lake, wide, ConsistencyConfig{Ratio: 0.5, Seed: 42})
	if !errors.Is(err, ErrConsistencyMismatch) {
		t.Fatalf("全部不同必须报不一致，得到 %v", err)
	}
	if first.Sampled != 5 {
		t.Fatalf("10 个键抽 50%% 应为 5 条，得到 %d", first.Sampled)
	}

	// 打乱两态输入顺序，抽到的键必须完全相同。
	reversedLake := make([]ConsistencyRow, len(lake))
	reversedWide := make([]ConsistencyRow, len(wide))
	for i := range lake {
		reversedLake[len(lake)-1-i] = lake[i]
		reversedWide[len(wide)-1-i] = wide[i]
	}
	second, err := AuditConsistency(reversedLake, reversedWide, ConsistencyConfig{Ratio: 0.5, Seed: 42})
	if !errors.Is(err, ErrConsistencyMismatch) {
		t.Fatalf("全部不同必须报不一致，得到 %v", err)
	}
	if len(first.Mismatches) != len(second.Mismatches) {
		t.Fatalf("同样本数应一致：%d vs %d", len(first.Mismatches), len(second.Mismatches))
	}
	for i := range first.Mismatches {
		if first.Mismatches[i].Symbol != second.Mismatches[i].Symbol ||
			first.Mismatches[i].TradeDate != second.Mismatches[i].TradeDate {
			t.Fatalf("抽样结果随输入顺序变化：%+v vs %+v", first.Mismatches[i], second.Mismatches[i])
		}
	}
}

// PIT：as_of 非零时，未知可见性与未来行被排除并计数；不静默丢行。
func TestConsistencyAuditAppliesPITFilter(t *testing.T) {
	asOf := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	lake := []ConsistencyRow{
		consistencyRowAt("600519.SH", "2026-11-02", asOf.Add(-time.Hour), `{"close":2}`),
		consistencyRowAt("600519.SH", "2026-11-03", time.Time{}, `{"close":3}`),
		consistencyRowAt("600519.SH", "2026-11-04", asOf.Add(time.Hour), `{"close":4}`),
	}
	wide := []ConsistencyRow{
		consistencyRowAt("600519.SH", "2026-11-02", asOf.Add(-time.Hour), `{"close":2}`),
	}
	report, err := AuditConsistency(lake, wide, ConsistencyConfig{Ratio: 1, Seed: 3, AsOf: asOf})
	if err != nil {
		t.Fatalf("PIT 过滤后应只剩一个一致键：%v", err)
	}
	if report.TotalKeys != 1 || report.Sampled != 1 {
		t.Fatalf("应只剩 1 个可见键，得到 total=%d sampled=%d", report.TotalKeys, report.Sampled)
	}
	if report.DroppedUnknown != 1 || report.DroppedFuture != 1 {
		t.Fatalf("未知/未来应各计 1 行，得到 unknown=%d future=%d", report.DroppedUnknown, report.DroppedFuture)
	}
}

func TestConsistencyAuditRejectsInvalidConfigAndInput(t *testing.T) {
	row := consistencyRow("600519.SH", "2026-11-02", `{"close":2}`)
	for _, ratio := range []float64{0, -0.1, 1.1} {
		if _, err := AuditConsistency([]ConsistencyRow{row}, nil, ConsistencyConfig{Ratio: ratio, Seed: 1}); !errors.Is(err, ErrConsistencyConfig) {
			t.Fatalf("ratio=%v 应报 ErrConsistencyConfig，得到 %v", ratio, err)
		}
	}
	badDate := consistencyRow("600519.SH", "2026/11/02", `{"close":2}`)
	if _, err := AuditConsistency([]ConsistencyRow{badDate}, nil, ConsistencyConfig{Ratio: 1, Seed: 1}); !errors.Is(err, ErrConsistencyInput) {
		t.Fatalf("非 ISO 日期应报 ErrConsistencyInput，得到 %v", err)
	}
	badPayload := consistencyRow("600519.SH", "2026-11-02", `{not json`)
	if _, err := AuditConsistency([]ConsistencyRow{badPayload}, []ConsistencyRow{badPayload}, ConsistencyConfig{Ratio: 1, Seed: 1}); !errors.Is(err, ErrConsistencyInput) {
		t.Fatalf("坏 payload 应报 ErrConsistencyInput，得到 %v", err)
	}
}
