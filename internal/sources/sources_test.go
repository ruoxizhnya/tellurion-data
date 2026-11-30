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
}
