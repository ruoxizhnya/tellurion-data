package sources

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/ingest"
)

// 模块清单的唯一职责：把外部模块登记进挂载面。它坏了的表现是「配了
// DATA_SOURCES 却装不上」，而 `internal/ingest` 的套件看不出来（那边没有
// import 这个包）。
func TestRegister_MakesExternalModulesMountable(t *testing.T) {
	require.NoError(t, Register())
	require.NoError(t, Register(), "注册必须幂等：装配处可能重复调用")

	cfg, err := ingest.ParseMountConfig([]string{
		"DATA_SOURCES=mockfeed",
		"DATA_SOURCE_MOCKFEED_ENABLED=true",
	})
	require.NoError(t, err)

	reg, err := ingest.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err)

	got, err := reg.Get("mockfeed")
	require.NoError(t, err, "登记没生效时，配置里点名一个不存在的模块会直接让启动失败")
	adapter, ok := got.(ingest.DataSourceAdapter)
	require.True(t, ok)
	assert.True(t, adapter.Enabled())

	// ADR-0016：`altfeed` 走的是**同一条**登记路径——清单里一行，配置里一个名字。
	// 这条断言就是「接新源只加一行登记」这句话的判据：删掉 `sources.go` 里那行，它会红。
	cfg, err = ingest.ParseMountConfig([]string{
		"DATA_SOURCES=altfeed",
		"DATA_SOURCE_ALTFEED_ENABLED=true",
	})
	require.NoError(t, err)
	reg, err = ingest.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err)

	got, err = reg.Get("altfeed")
	require.NoError(t, err, "altfeed 没登记时这里会红——它就是那一行登记的作用")
	adapter, ok = got.(ingest.DataSourceAdapter)
	require.True(t, ok)
	assert.True(t, adapter.Enabled())

	// 登记 ≠ 启用：只配 DATA_SOURCES 不配开关，装得上但不出网。
	cfg, err = ingest.ParseMountConfig([]string{"DATA_SOURCES=altfeed"})
	require.NoError(t, err)
	reg, err = ingest.Mount(ingest.Transports{}, cfg)
	require.NoError(t, err)
	got, err = reg.Get("altfeed")
	require.NoError(t, err)
	adapter, ok = got.(ingest.DataSourceAdapter)
	require.True(t, ok)
	assert.False(t, adapter.Enabled(), "altfeed 默认必须关闸")
}
