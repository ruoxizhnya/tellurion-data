package ingest

// 挂载期校验（无库）：形状自洽、表已登记且在 A 集、不许抢内置类型、
// 不许两个模块声明同一 data_type（DATA-WRITE-SPEC-REGISTRY）。
//
// 刻意只登记**合法**模块，坏形状直接打 `validateWriteSpecs` / `attachWriteSpecs`：
// 模块表是进程级全局的，往里面塞坏模块会让同包其它用例（默认顺序挂载）连带变红。

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
)

// specAdapter 是最小的可挂载 adapter：只为了让模块能过 Mount。
type specAdapter struct {
	AdapterBase
	types []string
}

func newSpecAdapter(name string, types ...string) *specAdapter {
	return &specAdapter{AdapterBase: NewAdapterBase(name, true), types: types}
}

func (a *specAdapter) SupportedTypes() []string { return a.types }

func (a *specAdapter) Declarations() []ConnectorDeclaration {
	out := make([]ConnectorDeclaration, 0, len(a.types))
	for _, dataType := range a.types {
		out = append(out, ConnectorDeclaration{
			DataType:      dataType,
			TimeSemantics: market.VisibleAfterClose,
			VisibleField:  VisibleFieldTradeTime,
			Frequency:     market.FreqSpecDaily,
		})
	}
	return out
}

func (a *specAdapter) Schema(dataType string) (DataSchema, error) {
	return DataSchema{DataType: dataType, Fields: []SchemaField{
		{Name: "close", Type: "float", Required: true, Unit: "yuan"},
	}}, nil
}

func (a *specAdapter) Type() AdapterType                 { return AdapterTypeHTTP }
func (a *specAdapter) RateLimit() RateLimitConfig        { return RateLimitConfig{} }
func (a *specAdapter) HealthCheck(context.Context) error { return nil }

func (a *specAdapter) Fetch(context.Context, FetchRequest) (*FetchResponse, error) {
	return &FetchResponse{Source: a.Name(), FetchedAt: time.Now().UTC()}, nil
}

// validSpec 是一条形状自洽的声明（落在 A 集表上）。
func validSpec(dataType string) WriteSpec {
	return WriteSpec{
		DataType:    dataType,
		Table:       "ohlcv_daily_qfq",
		Columns:     []string{"symbol", "trade_date", "close", "visible_at"},
		PK:          []string{"symbol", "trade_date"},
		Numeric:     []string{"close"},
		DateColumns: []string{"trade_date"},
	}
}

// 合法声明：挂载通过，声明挂到注册表上（装配层据此交给写面）。
func TestMount_WriteSpecAcceptedAndPublished(t *testing.T) {
	module := SourceModule{
		Name: "spec_ok",
		Factory: func(MountContext) (DataSourceAdapter, error) {
			return newSpecAdapter("spec_ok", "spec_ok_daily"), nil
		},
		WriteSpecs: []WriteSpec{validSpec("spec_ok_daily")},
	}
	if err := RegisterModule(module); err != nil {
		require.ErrorIs(t, err, ErrModuleAlreadyRegistered)
	}
	reg, err := Mount(Transports{}, MountConfig{Order: []string{"spec_ok"}})
	require.NoError(t, err)

	specs := reg.WriteSpecs()
	require.Len(t, specs, 1)
	assert.Equal(t, "spec_ok_daily", specs[0].DataType)
	assert.Equal(t, "ohlcv_daily_qfq", specs[0].Table)
}

// 不声明 WriteSpec 的模块照常挂载（声明面与写面形状是两件事）。
func TestMount_ModuleWithoutWriteSpecStillMounts(t *testing.T) {
	module := SourceModule{
		Name: "spec_none",
		Factory: func(MountContext) (DataSourceAdapter, error) {
			return newSpecAdapter("spec_none", "spec_none_daily"), nil
		},
	}
	if err := RegisterModule(module); err != nil {
		require.ErrorIs(t, err, ErrModuleAlreadyRegistered)
	}
	reg, err := Mount(Transports{}, MountConfig{Order: []string{"spec_none"}})
	require.NoError(t, err)

	for _, spec := range reg.WriteSpecs() {
		assert.NotEqual(t, "spec_none_daily", spec.DataType)
	}
}

// attachOnly 用一条声明走 attachWriteSpecs（挂载期实际执行的那条路径）。
//
// 刻意不直接调 `validateWriteSpecs`：那样即使 attach 把校验删掉，用例仍然绿——
// 断言必须绑在真正被调用的那一层上。
func attachOnly(spec WriteSpec) error {
	known := map[string]SourceModule{"m": {Name: "m", WriteSpecs: []WriteSpec{spec}}}
	built := map[string]DataSourceAdapter{"m": newSpecAdapter("m", spec.DataType)}
	return attachWriteSpecs(NewRegistry(), []string{"m"}, known, built)
}

// 表必须由 `internal/schema` 登记：建表权不下放。
func TestWriteSpec_RejectsTableNotOwnedBySchema(t *testing.T) {
	spec := validSpec("spec_unknown_daily")
	spec.Table = "my_own_table"

	err := attachOnly(spec)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrWriteSpecInvalid)
	assert.Contains(t, err.Error(), "not registered in internal/schema")
}

// 主键必须在列里。
func TestWriteSpec_RejectsPrimaryKeyOutsideColumns(t *testing.T) {
	spec := validSpec("spec_bad_pk_daily")
	spec.PK = []string{"symbol", "ts"}

	err := attachOnly(spec)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrWriteSpecInvalid)
	assert.Contains(t, err.Error(), `"ts" is not in Columns`)
}

// 列重复 / Numeric 与 DateColumns 撞同一列 / 没有主键，都在挂载期拒。
func TestWriteSpec_RejectsSelfContradictorySpec(t *testing.T) {
	dup := validSpec("spec_dup_daily")
	dup.Columns = []string{"symbol", "trade_date", "close", "close"}
	require.ErrorIs(t, attachOnly(dup), ErrWriteSpecInvalid)

	overlap := validSpec("spec_overlap_daily")
	overlap.Numeric = []string{"trade_date"}
	overlap.DateColumns = []string{"trade_date"}
	err := attachOnly(overlap)
	require.ErrorIs(t, err, ErrWriteSpecInvalid)
	assert.Contains(t, err.Error(), "both Numeric and DateColumns")

	noPK := validSpec("spec_no_pk_daily")
	noPK.PK = nil
	require.ErrorIs(t, attachOnly(noPK), ErrWriteSpecInvalid)
}

// 不许抢内置 connector 已经服务的 data_type（同一类型两套形状）。
func TestAttachWriteSpecs_RejectsBuiltinShadow(t *testing.T) {
	builtin := "tushare"
	known := map[string]SourceModule{
		builtin: {Name: builtin},
		"m":     {Name: "m", WriteSpecs: []WriteSpec{validSpec(DataTypeOHLCDaily)}},
	}
	built := map[string]DataSourceAdapter{
		builtin: newSpecAdapter(builtin, DataTypeOHLCDaily),
	}

	err := attachWriteSpecs(NewRegistry(), []string{builtin, "m"}, known, built)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrWriteSpecInvalid)
	assert.Contains(t, err.Error(), "already serves")
}

// 两个外部模块声明同一 data_type：谁生效取决于顺序，拒掉。
func TestAttachWriteSpecs_RejectsDuplicateAcrossModules(t *testing.T) {
	known := map[string]SourceModule{
		"a": {Name: "a", WriteSpecs: []WriteSpec{validSpec("spec_shared_daily")}},
		"b": {Name: "b", WriteSpecs: []WriteSpec{validSpec("spec_shared_daily")}},
	}
	built := map[string]DataSourceAdapter{
		"a": newSpecAdapter("a", "spec_shared_daily"),
		"b": newSpecAdapter("b", "spec_shared_daily"),
	}

	err := attachWriteSpecs(NewRegistry(), []string{"a", "b"}, known, built)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrWriteSpecInvalid)
	assert.Contains(t, err.Error(), "declared by both")
}

// 合法声明：发布到注册表，且不是内置类型（不覆盖内置映射）。
func TestAttachWriteSpecs_PublishesOnlyDeclaredModules(t *testing.T) {
	known := map[string]SourceModule{
		"a": {Name: "a", WriteSpecs: []WriteSpec{validSpec("spec_a_daily")}},
		"b": {Name: "b"},
	}
	built := map[string]DataSourceAdapter{
		"a": newSpecAdapter("a", "spec_a_daily"),
		"b": newSpecAdapter("b", "spec_b_daily"),
	}
	reg := NewRegistry()
	require.NoError(t, attachWriteSpecs(reg, []string{"a", "b"}, known, built))

	specs := reg.WriteSpecs()
	require.Len(t, specs, 1)
	assert.Equal(t, "spec_a_daily", specs[0].DataType)
}
