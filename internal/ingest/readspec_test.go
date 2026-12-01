package ingest

import (
	"errors"
	"strings"
	"testing"
)

// readSpecWrites 是校验用的写面声明（形状自洽）。
func readSpecWrites() map[string]WriteSpec {
	return map[string]WriteSpec{
		"probe_daily": {
			DataType: "probe_daily",
			Table:    "ohlcv_daily_qfq",
			Columns:  []string{"symbol", "trade_date", "close", "turnover", "visible_at"},
			PK:       []string{"symbol", "trade_date"},
		},
	}
}

// TestReadSpec_Validation 是挂载期读面声明的判据（DATA-READ-SPEC-REGISTRY）：
// 只声明「区间列 + 可见时间锚点」，其余从写面派生；形状不自洽 ⇒ 挂载期就拒，
// 不留到请求时才发现。
func TestReadSpec_Validation(t *testing.T) {
	writes := readSpecWrites()

	good := ReadSpec{DataType: "probe_daily", TimeColumn: "trade_date", VisibleColumn: "visible_at", Omit: []string{"turnover"}}
	spec, err := good.validate(writes)
	if err != nil {
		t.Fatalf("自洽声明必须通过：%v", err)
	}
	if len(spec.Omit) != 1 || spec.Omit[0] != "turnover" {
		t.Fatalf("Omit 应归一为 [turnover]，得到 %v", spec.Omit)
	}

	cases := []struct {
		name string
		spec ReadSpec
		want string
	}{
		{"缺 data_type", ReadSpec{TimeColumn: "trade_date", VisibleColumn: "visible_at"}, "empty data_type"},
		{"没有同名写面", ReadSpec{DataType: "nope", TimeColumn: "trade_date", VisibleColumn: "visible_at"}, "has no write spec"},
		{"缺区间列", ReadSpec{DataType: "probe_daily", VisibleColumn: "visible_at"}, "declares no time column"},
		{"缺可见锚点", ReadSpec{DataType: "probe_daily", TimeColumn: "trade_date"}, "declares no visible column"},
		{"区间列不在写面", ReadSpec{DataType: "probe_daily", TimeColumn: "ts", VisibleColumn: "visible_at"}, "time column \"ts\""},
		{"锚点不在写面", ReadSpec{DataType: "probe_daily", TimeColumn: "trade_date", VisibleColumn: "created_at"}, "visible column \"created_at\""},
		{"Omit 不在写面", ReadSpec{DataType: "probe_daily", TimeColumn: "trade_date", VisibleColumn: "visible_at", Omit: []string{"secret"}}, "omits column \"secret\""},
		{"Omit 拿掉区间列", ReadSpec{DataType: "probe_daily", TimeColumn: "trade_date", VisibleColumn: "visible_at", Omit: []string{"trade_date"}}, "which the read face needs"},
		{"Omit 拿掉锚点", ReadSpec{DataType: "probe_daily", TimeColumn: "trade_date", VisibleColumn: "visible_at", Omit: []string{"visible_at"}}, "which the read face needs"},
		{"Omit 重复", ReadSpec{DataType: "probe_daily", TimeColumn: "trade_date", VisibleColumn: "visible_at", Omit: []string{"turnover", "turnover"}}, "twice"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.spec.validate(writes)
			if !errors.Is(err, ErrReadSpecInvalid) {
				t.Fatalf("必须按 ErrReadSpecInvalid 拒绝，得到 %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("拒绝理由应点名 %q，得到 %q", tc.want, err.Error())
			}
		})
	}
}

// TestAttachReadSpecs_RejectsDuplicateClaim 钉住「一个 data_type 只能由一个模块
// 声明读面」——两个模块声明同一个类型时，读面到底读哪张表会变成隐式顺序。
func TestAttachReadSpecs_RejectsDuplicateClaim(t *testing.T) {
	reg := &Registry{}
	reg.specs = []WriteSpec{readSpecWrites()["probe_daily"]}

	known := map[string]SourceModule{
		"a": {Name: "a", ReadSpecs: []ReadSpec{{DataType: "probe_daily", TimeColumn: "trade_date", VisibleColumn: "visible_at"}}},
		"b": {Name: "b", ReadSpecs: []ReadSpec{{DataType: "probe_daily", TimeColumn: "trade_date", VisibleColumn: "visible_at"}}},
	}
	err := attachReadSpecs(reg, []string{"a", "b"}, known)
	if !errors.Is(err, ErrReadSpecInvalid) {
		t.Fatalf("重复声明必须拒绝，得到 %v", err)
	}
	if !strings.Contains(err.Error(), "read-declared by both") {
		t.Fatalf("拒绝理由应点名两个模块，得到 %q", err.Error())
	}
	if len(reg.ReadSpecs()) != 0 {
		t.Fatalf("拒绝后不许留下半份读面声明：%+v", reg.ReadSpecs())
	}
}
