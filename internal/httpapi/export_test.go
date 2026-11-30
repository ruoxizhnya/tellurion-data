package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/serving"
)

// DATA-V2-READONLY-SNAPSHOT-EXPORT（ADR-042 D1/D6/D7/D10）：
// `GET /datasets/{hash}/export` 是只读研究快照导出面，身份复用
// `dataset_snapshot_hash` 六项，不新建 Manifest。

func exportURL(hash string) string { return "/datasets/" + hash + "/export" }

func resolveHash(t *testing.T, srv *Server) string {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, resolveQuery, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Hash string `json:"dataset_hash"`
	}
	require.NoError(t, jsonUnmarshal(rec.Body.Bytes(), &body))
	require.NotEmpty(t, body.Hash)
	return body.Hash
}

func getExport(t *testing.T, srv *Server, hash, query string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, exportURL(hash)+query, nil))
	return rec
}

// 夹具：缓存里塞一条 visible_at > as_of 的行（模拟被篡改 / 串号的快照）。
// 导出必须响亮失败，不得静默丢弃那一行后「看起来正常」。
func poisonedAggregator(t *testing.T) (*serving.Aggregator, string) {
	t.Helper()
	asOf := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	universe := []string{"600519.SH"}
	calendar := []time.Time{time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)}
	meta := serving.Metadata{
		Universe:        universe,
		UniverseHash:    contracts.UniverseHash(universe),
		WindowStart:     calendar[0],
		WindowEnd:       calendar[0],
		Frequency:       "1d",
		DataVersion:     "1d:2026-01-05+n=1#c=0123456789abcdef",
		CalendarHash:    contracts.CalendarHash(calendar),
		AdjustmentBasis: "qfq",
		AsOf:            asOf,
	}
	bars := map[string][]market.OHLCV{
		"600519.SH": {{
			Symbol: "600519.SH",
			Date:   calendar[0],
			Open:   1, High: 2, Low: 0.5, Close: 1.5, Volume: 100,
			Frequency: market.Freq1d,
			VisibleAt: asOf.Add(30 * 24 * time.Hour), // 未来行
		}},
	}
	input := contracts.DatasetSnapshotInput{
		Universe:        meta.Universe,
		Window:          contracts.DateRange{Start: meta.WindowStart, End: meta.WindowEnd},
		Frequency:       meta.Frequency,
		DataVersion:     meta.DataVersion,
		Calendar:        calendar,
		AdjustmentBasis: meta.AdjustmentBasis,
	}
	hash := input.Hash()

	cache := serving.NewCache()
	_, err := cache.Store(hash, meta, calendar, bars)
	require.NoError(t, err)
	agg, err := serving.New(serving.Options{
		Bars:     &fakeBars{},
		Universe: &fakeUniverse{symbols: universe},
		Calendar: fakeCalendar{},
		Versions: fakeVersions{},
		Cache:    cache,
	})
	require.NoError(t, err)
	return agg, hash
}

func TestSnapshotExport_FutureRowRejected(t *testing.T) {
	agg, hash := poisonedAggregator(t)
	srv := New(agg, WithAuthorizer(allowAllAuthorizer{}), WithExports(serving.NewMemoryExportStore()))

	rec := getExport(t, srv, hash, "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)

	var body errorBody
	require.NoError(t, jsonUnmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "export_pit_violation", body.Error.Code,
		"未来行必须给出明确错误码（fail-visible，不静默丢弃）")
	require.Contains(t, body.Error.Message, "600519.SH")
}

func TestSnapshotExport_ImmutableAndIdempotent(t *testing.T) {
	agg := newTestAggregator(t, []string{"600519.SH"})
	store := serving.NewMemoryExportStore()
	srv := New(agg, WithAuthorizer(allowAllAuthorizer{}), WithExports(store))
	hash := resolveHash(t, srv)

	first := getExport(t, srv, hash, "")
	require.Equal(t, http.StatusOK, first.Code)
	require.Equal(t, "application/json; charset=utf-8", first.Header().Get("Content-Type"))
	require.NotEmpty(t, first.Header().Get("X-Export-Id"))

	sum := sha256.Sum256(first.Body.Bytes())
	require.Equal(t, hex.EncodeToString(sum[:]), first.Header().Get("X-Export-SHA256"))

	// 真实时钟推进后再请求一次：内容不变 ⇒ 必须命中同一个对象（不可变 + 幂等）。
	time.Sleep(5 * time.Millisecond)
	second := getExport(t, srv, hash, "?format=json")
	require.Equal(t, http.StatusOK, second.Code)
	require.Equal(t, first.Header().Get("X-Export-Id"), second.Header().Get("X-Export-Id"),
		"内容相同必须命中同一 export_id")
	require.Equal(t, first.Header().Get("X-Export-SHA256"), second.Header().Get("X-Export-SHA256"))
	require.Equal(t, first.Body.Bytes(), second.Body.Bytes(), "两次导出必须逐字节一致")

	stored, ok := store.Get(first.Header().Get("X-Export-Id"))
	require.True(t, ok, "导出物落研究区（对象存在）")
	require.Equal(t, first.Body.Bytes(), stored, "响应体就是对象本体的字节")

	// 包里逐项可验：六分量 + as_of + 每行 visible_at。
	var pkg serving.ExportPackage
	require.NoError(t, jsonUnmarshal(first.Body.Bytes(), &pkg))
	require.Equal(t, hash, pkg.DatasetHash)
	require.False(t, pkg.AsOf.IsZero())
	require.Equal(t, pkg.Metadata.DataVersion, pkg.Metadata.DataVersion)
	require.NotEmpty(t, pkg.Metadata.UniverseHash)
	require.NotEmpty(t, pkg.Metadata.CalendarHash)
	require.NotEmpty(t, pkg.Metadata.AdjustmentBasis)
	require.Equal(t, "1d", pkg.Metadata.Frequency)
	require.NotEmpty(t, pkg.Bars)
	for _, series := range pkg.Bars {
		for _, bar := range series {
			require.False(t, bar.VisibleAt.IsZero())
			require.False(t, bar.VisibleAt.After(pkg.AsOf))
		}
	}

	rec := getExport(t, srv, hash, "?format=csv")
	require.Equal(t, http.StatusBadRequest, rec.Code, "未知格式是调用方错误，不是 500")
}

func TestSnapshotExport_UnregisteredVersionLabeled(t *testing.T) {
	// 默认夹具的版本器返回 `tushare-2026.01`，不是登记形状。
	agg := newTestAggregator(t, []string{"600519.SH"})
	srv := New(agg, WithAuthorizer(allowAllAuthorizer{}))
	hash := resolveHash(t, srv)

	rec := getExport(t, srv, hash, "")
	require.Equal(t, http.StatusOK, rec.Code)

	var pkg serving.ExportPackage
	require.NoError(t, jsonUnmarshal(rec.Body.Bytes(), &pkg))
	require.False(t, pkg.DataVersionRegistered,
		"未登记版本必须显式标注；禁止据此做重放一致性判定（ADR-042 D7）")
	require.NotEmpty(t, pkg.Metadata.DataVersion, "原值仍回显（身份不因标注而改写）")
}

func TestSnapshotExport_ConflictIs500(t *testing.T) {
	agg := newTestAggregator(t, []string{"600519.SH"})

	// 先取一次，拿到 export_id 与包字节。
	probe := New(agg, WithAuthorizer(allowAllAuthorizer{}))
	hash := resolveHash(t, probe)
	first := getExport(t, probe, hash, "")
	require.Equal(t, http.StatusOK, first.Code)
	exportID := first.Header().Get("X-Export-Id")

	// 同一个 export_id 下预置异字节（模拟对象被改）⇒ 必须响亮失败，不覆盖。
	store := serving.NewMemoryExportStore()
	require.NoError(t, store.Put(exportID, []byte("tampered"), time.Now().UTC()))
	srv := New(agg, WithAuthorizer(allowAllAuthorizer{}), WithExports(store))

	rec := getExport(t, srv, hash, "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	var body errorBody
	require.NoError(t, jsonUnmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "export_conflict", body.Error.Code)
}

func TestSnapshotExport_UnknownHashIs404(t *testing.T) {
	srv := New(newTestAggregator(t, []string{"600519.SH"}), WithAuthorizer(allowAllAuthorizer{}))
	rec := getExport(t, srv, "deadbeef", "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestSnapshotExport_UnwiredFailsClosed(t *testing.T) {
	srv := New(nil, WithAuthorizer(allowAllAuthorizer{}))
	rec := getExport(t, srv, "any", "")
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
}
