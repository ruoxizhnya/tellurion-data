package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/serving"
	"tellurion-data/internal/universe"
)

// fixtureUniverseRaw 读取 50 票夹具（与 `internal/universe` 的测试同一份文件；
// 夹具的 hash 已由 contracts 的 canonical 规则固定）。
func fixtureUniverseRaw(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("../universe/testdata/universe_50.json")
	require.NoError(t, err)
	return raw
}

// fakeUniverseStore 是登记面的内存实现：同身份同 hash 幂等，异内容冲突。
type fakeUniverseStore struct {
	records map[string]universe.Record
	hashes  map[string]string // content_hash -> identity
}

func newFakeUniverseStore() *fakeUniverseStore {
	return &fakeUniverseStore{
		records: make(map[string]universe.Record),
		hashes:  make(map[string]string),
	}
}

func (f *fakeUniverseStore) Register(_ context.Context, rec universe.Record) (bool, error) {
	key := rec.UniverseID + "/" + rec.Version
	if existing, ok := f.records[key]; ok {
		if existing.ContentHash == rec.ContentHash {
			return false, nil
		}
		return false, errors.New("fake: immutable conflict")
	}
	if other, ok := f.hashes[rec.ContentHash]; ok {
		return false, errors.New("fake: hash conflict with " + other)
	}
	rec.CreatedAt = time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	f.records[key] = rec
	f.hashes[rec.ContentHash] = key
	return true, nil
}

func (f *fakeUniverseStore) Get(_ context.Context, id, version string) (universe.Record, error) {
	rec, ok := f.records[id+"/"+version]
	if !ok {
		return universe.Record{}, fmt.Errorf("%w: %s/%s", universe.ErrNotFound, id, version)
	}
	return rec, nil
}

// fakeListingWindows 返回给定窗口（nil = 空市场）。
type fakeListingWindows struct {
	windows []serving.ListingWindow
	err     error
}

func (f fakeListingWindows) ListingWindows(context.Context, time.Time) ([]serving.ListingWindow, error) {
	return f.windows, f.err
}

func fixtureWindows(t *testing.T) []serving.ListingWindow {
	t.Helper()
	cs, err := universe.Parse(fixtureUniverseRaw(t))
	require.NoError(t, err)
	out := make([]serving.ListingWindow, 0, len(cs.Spec.Members))
	for _, m := range cs.Spec.Members {
		listed, err := time.Parse("2006-01-02", m.ListedOn)
		require.NoError(t, err)
		win := serving.ListingWindow{Symbol: m.Symbol, ListDate: listed}
		if m.DelistedOn != nil {
			d, err := time.Parse("2006-01-02", *m.DelistedOn)
			require.NoError(t, err)
			win.DelistDate = &d
			win.Delisted = true
		}
		out = append(out, win)
	}
	return out
}

func newResearchServer(store UniverseSpecRegistry, windows UniverseListingWindows) *Server {
	return New(nil,
		WithAuthorizer(allowAllAuthorizer{}),
		WithRateLimit(0, 0),
		WithUniverseSpecs(store, windows),
	)
}

func doResearch(t *testing.T, h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, target, nil)
	} else {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestResearchUniverseRegisterAndRead 覆盖登记 → 幂等 → 读回。
func TestResearchUniverseRegisterAndRead(t *testing.T) {
	store := newFakeUniverseStore()
	srv := newResearchServer(store, fakeListingWindows{windows: fixtureWindows(t)})
	h := srv.Routes()

	first := doResearch(t, h, http.MethodPost, "/internal/research/universes", string(fixtureUniverseRaw(t)))
	require.Equal(t, http.StatusCreated, first.Code, first.Body.String())
	var created universeRegistrationBody
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &created), first.Body.String())
	assert.True(t, created.Created)
	assert.Equal(t, "ev44-2-replay", created.UniverseID)
	assert.Equal(t, "v1", created.Version)
	assert.Equal(t, "retrospective_replay", created.RegistrationMode)
	assert.Equal(t, "research_only", created.EvidenceEligibility)
	assert.Equal(t, "not_asserted", created.PITAssertion)
	assert.Len(t, created.ContentHash, 64)

	second := doResearch(t, h, http.MethodPost, "/internal/research/universes", string(fixtureUniverseRaw(t)))
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	var idempotent universeRegistrationBody
	require.NoError(t, json.Unmarshal(second.Body.Bytes(), &idempotent))
	assert.False(t, idempotent.Created, "同身份同 hash 的重复提交必须幂等")
	assert.Equal(t, created.ContentHash, idempotent.ContentHash)

	get := doResearch(t, h, http.MethodGet, "/internal/research/universes/ev44-2-replay/v1", "")
	require.Equal(t, http.StatusOK, get.Code, get.Body.String())
	var read universeReadBody
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &read))
	assert.Equal(t, created.ContentHash, read.ContentHash)
	assert.Equal(t, "retrospective_replay", read.RegistrationMode)
	assert.Equal(t, "not_asserted", read.PITAssertion)
	require.NotEmpty(t, read.Canonical)
	assert.Contains(t, string(read.Canonical), `"universe_id":"ev44-2-replay"`,
		"读面必须原样回 canonical（无空白 JSON）")

	missing := doResearch(t, h, http.MethodGet, "/internal/research/universes/no-such/v1", "")
	assert.Equal(t, http.StatusNotFound, missing.Code)
	assert.Contains(t, missing.Body.String(), "universe_not_found")
}

// TestResearchUniverseHashMismatch：改字节不换 hash ⇒ 400 hash_mismatch。
func TestResearchUniverseHashMismatch(t *testing.T) {
	srv := newResearchServer(newFakeUniverseStore(), fakeListingWindows{windows: fixtureWindows(t)})
	body := strings.Replace(string(fixtureUniverseRaw(t)), "ev44-2-replay", "ev44-2-replay-x", 1)
	rec := doResearch(t, srv.Routes(), http.MethodPost, "/internal/research/universes", body)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "hash_mismatch")
}

// TestResearchUniverseUnknownField：未知字段 ⇒ 400 unknown_field 并点名。
func TestResearchUniverseUnknownField(t *testing.T) {
	srv := newResearchServer(newFakeUniverseStore(), fakeListingWindows{windows: fixtureWindows(t)})
	body := strings.Replace(string(fixtureUniverseRaw(t)), "\n}", ",\n  \"dynamic_screening\": true\n}", 1)
	rec := doResearch(t, srv.Routes(), http.MethodPost, "/internal/research/universes", body)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "unknown_field")
	assert.Contains(t, rec.Body.String(), "dynamic_screening")
}

// TestResearchUniverseResolve 覆盖解析的研究口径与退市边界。
func TestResearchUniverseResolve(t *testing.T) {
	store := newFakeUniverseStore()
	srv := newResearchServer(store, fakeListingWindows{windows: fixtureWindows(t)})
	h := srv.Routes()
	require.Equal(t, http.StatusCreated,
		doResearch(t, h, http.MethodPost, "/internal/research/universes", string(fixtureUniverseRaw(t))).Code)

	reset := doResearch(t, h, http.MethodPost,
		"/internal/research/universes/ev44-2-replay/v1/resolve", `{"as_of":"2025-01-02"}`)
	require.Equal(t, http.StatusOK, reset.Code, reset.Body.String())
	var res universe.Resolution
	require.NoError(t, json.Unmarshal(reset.Body.Bytes(), &res))
	assert.Equal(t, "retrospective_replay", res.RegistrationMode)
	assert.Equal(t, "research_only", res.EvidenceEligibility)
	assert.Equal(t, "not_asserted", res.PITAssertion)
	assert.False(t, res.PITEligible, "显式 symbols 不是历史 PIT 合格")
	assert.Equal(t, universe.ResolutionOK, res.Status)
	require.Len(t, res.Symbols, 49)
	assert.NotContains(t, res.Symbols, "600007.SH", "有效区间开始前已退市的票不得入选")

	// 退市日当天仍算在市；次日剔除。
	onDelist := doResearch(t, h, http.MethodPost,
		"/internal/research/universes/ev44-2-replay/v1/resolve", `{"as_of":"2026-11-02"}`)
	require.Equal(t, http.StatusOK, onDelist.Code)
	var onRes universe.Resolution
	require.NoError(t, json.Unmarshal(onDelist.Body.Bytes(), &onRes))
	assert.Contains(t, onRes.Symbols, "600003.SH")

	afterDelist := doResearch(t, h, http.MethodPost,
		"/internal/research/universes/ev44-2-replay/v1/resolve", `{"as_of":"2026-11-03"}`)
	require.Equal(t, http.StatusOK, afterDelist.Code)
	var afterRes universe.Resolution
	require.NoError(t, json.Unmarshal(afterDelist.Body.Bytes(), &afterRes))
	assert.NotContains(t, afterRes.Symbols, "600003.SH", "退市后不得伪造成交")
}

// TestResearchUniverseResolveMissingListing：缺 listing 数据给不可判，不默认放行。
func TestResearchUniverseResolveMissingListing(t *testing.T) {
	store := newFakeUniverseStore()
	// 去掉 000001.SZ 的市场窗口。
	windows := fixtureWindows(t)
	filtered := windows[:0]
	for _, w := range windows {
		if w.Symbol != "000001.SZ" {
			filtered = append(filtered, w)
		}
	}
	srv := newResearchServer(store, fakeListingWindows{windows: filtered})
	h := srv.Routes()
	require.Equal(t, http.StatusCreated,
		doResearch(t, h, http.MethodPost, "/internal/research/universes", string(fixtureUniverseRaw(t))).Code)

	rec := doResearch(t, h, http.MethodPost,
		"/internal/research/universes/ev44-2-replay/v1/resolve", `{"as_of":"2025-01-02"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res universe.Resolution
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Equal(t, universe.ResolutionIncomplete, res.Status)
	assert.Equal(t, 1, res.UnavailableCount)
	assert.NotContains(t, res.Symbols, "000001.SZ")
	for _, m := range res.Members {
		if m.Symbol == "000001.SZ" {
			assert.Equal(t, universe.MemberUnavailable, m.Status)
			assert.False(t, m.Included)
			assert.NotEmpty(t, m.UnavailableReason)
		}
	}

	// 市场窗口全空 ⇒ 全部不可判、symbols 为空（不是「空票池成功」）。
	srvEmpty := newResearchServer(store, fakeListingWindows{})
	hEmpty := srvEmpty.Routes()
	empty := doResearch(t, hEmpty, http.MethodPost,
		"/internal/research/universes/ev44-2-replay/v1/resolve", `{"as_of":"2025-01-02"}`)
	require.Equal(t, http.StatusOK, empty.Code, empty.Body.String())
	var emptyRes universe.Resolution
	require.NoError(t, json.Unmarshal(empty.Body.Bytes(), &emptyRes))
	assert.Equal(t, universe.ResolutionIncomplete, emptyRes.Status)
	assert.Empty(t, emptyRes.Symbols)
	assert.Equal(t, 50, emptyRes.UnavailableCount)
}

// TestResearchUniverseResolveBadAsOf：区间外/坏格式都必须 400，不猜版本。
func TestResearchUniverseResolveBadAsOf(t *testing.T) {
	store := newFakeUniverseStore()
	srv := newResearchServer(store, fakeListingWindows{windows: fixtureWindows(t)})
	h := srv.Routes()
	require.Equal(t, http.StatusCreated,
		doResearch(t, h, http.MethodPost, "/internal/research/universes", string(fixtureUniverseRaw(t))).Code)

	for _, body := range []string{
		`{"as_of":"2025-01-01"}`,
		`{"as_of":"2026-11-14"}`,
		`{"as_of":"2025-1-2"}`,
		`{"as_of":"2025-01-02","extra":1}`,
		`{}`,
	} {
		rec := doResearch(t, h, http.MethodPost,
			"/internal/research/universes/ev44-2-replay/v1/resolve", body)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "body=%s resp=%s", body, rec.Body.String())
	}
}

// TestResearchUniverseFailClosedWhenUnwired：未接线 ⇒ 503，不返回空登记。
func TestResearchUniverseFailClosedWhenUnwired(t *testing.T) {
	srv := New(nil, WithAuthorizer(allowAllAuthorizer{}), WithRateLimit(0, 0))
	h := srv.Routes()
	for _, tc := range []struct{ method, target, body string }{
		{http.MethodPost, "/internal/research/universes", string(fixtureUniverseRaw(t))},
		{http.MethodGet, "/internal/research/universes/ev44-2-replay/v1", ""},
		{http.MethodPost, "/internal/research/universes/ev44-2-replay/v1/resolve", `{"as_of":"2025-01-02"}`},
	} {
		rec := doResearch(t, h, tc.method, tc.target, tc.body)
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Contains(t, rec.Body.String(), "dependency_unavailable")
	}
}
