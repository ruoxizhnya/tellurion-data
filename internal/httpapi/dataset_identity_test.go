package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain/market"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/serving"
)

// 快照身份只读面（`GET /datasets/{hash}/identity`，DATA-V2-DATASET-IDENTITY-READ）。
//
// 判据：能按 hash 查回**当时登记**的版本与采样口径；未登记 ⇒ 404 +
// `dataset_identity_not_registered`；重启（缓存空但登记面还在）仍可查。

// registeredVersion 返回登记形状的 data_version（`<freq>:<水位>+n=<行数>`）。
type registeredVersion struct{}

func (registeredVersion) DataVersion(_ context.Context, _ market.Frequency) (string, error) {
	return "1d:2026-01-09+n=1", nil
}

func identityAggregator(t *testing.T, versions serving.DataVersioner, registry serving.IdentityRegistry) *serving.Aggregator {
	t.Helper()
	agg, err := serving.New(serving.Options{
		Bars:       &fakeBars{},
		Universe:   &fakeUniverse{symbols: []string{"600519.SH"}},
		Calendar:   fakeCalendar{},
		Versions:   versions,
		Identities: registry,
		Now:        func() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) },
	})
	require.NoError(t, err)
	return agg
}

func TestDatasetIdentityReadFace(t *testing.T) {
	srv := newServer(identityAggregator(t, registeredVersion{}, serving.NewMemoryIdentityRegistry()))
	hash := resolveHash(t, srv)

	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/datasets/"+hash+"/identity", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	var got serving.RegisteredSnapshot
	require.NoError(t, jsonUnmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, hash, got.Identity.Hash)
	assert.True(t, got.DataVersionRegistered, "登记形状的版本必须在身份面显式为 true")
	assert.NotEmpty(t, got.Identity.DataVersion)
	assert.NotEmpty(t, got.Identity.Sampling.Digest, "采样口径是「这次身份对上了多少内容」的证据")
	assert.False(t, got.ResolvedAt.IsZero(), "可见时刻必须可追")
}

func TestDatasetIdentityNotRegistered(t *testing.T) {
	srv := newServer(identityAggregator(t, registeredVersion{}, serving.NewMemoryIdentityRegistry()))

	t.Run("从未 resolve 过的 hash", func(t *testing.T) {
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/datasets/deadbeef/identity", nil))
		require.Equal(t, http.StatusNotFound, rec.Code)

		var body errorBody
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, "dataset_identity_not_registered", body.Error.Code)
	})

	t.Run("data_version 未登记的快照没有身份", func(t *testing.T) {
		empty := newServer(identityAggregator(t, emptyVersion{}, serving.NewMemoryIdentityRegistry()))
		hash := resolveHash(t, empty)

		rec := httptest.NewRecorder()
		empty.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/datasets/"+hash+"/identity", nil))
		require.Equal(t, http.StatusNotFound, rec.Code)

		var body errorBody
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, "dataset_identity_not_registered", body.Error.Code,
			"身份缺失要显式 404，不能返回空对象冒充某一版数据")
	})
}

// 重启 = 新的 Aggregator（空缓存）+ 同一登记面：身份仍可查，且值不变。
func TestDatasetIdentitySurvivesRestart(t *testing.T) {
	registry := serving.NewMemoryIdentityRegistry()
	before := newServer(identityAggregator(t, registeredVersion{}, registry))
	hash := resolveHash(t, before)

	first := httptest.NewRecorder()
	before.Routes().ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/datasets/"+hash+"/identity", nil))
	require.Equal(t, http.StatusOK, first.Code)

	restarted := newServer(identityAggregator(t, registeredVersion{}, registry))
	after := httptest.NewRecorder()
	restarted.Routes().ServeHTTP(after, httptest.NewRequest(http.MethodGet, "/datasets/"+hash+"/identity", nil))
	require.Equal(t, http.StatusOK, after.Code)
	assert.Equal(t, first.Body.Bytes(), after.Body.Bytes(),
		"同一 hash 两次查身份必须逐字节一致")
}
