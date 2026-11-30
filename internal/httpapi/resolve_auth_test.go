package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ruoxizhnya/tellurion-kit/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-data/internal/serving"
)

// DATA-V2-RESOLVE-AUTH（data 腿）：resolve 纳管 secret 后，未授权必须是
// **可判定的 401 + 稳定错误码**，而不是把「没有版本」写成 401/404。
// 反之，未登记版本必须仍走 200 + `metadata.data_version: ""`——core 靠这个
// 空串区分「可降级的缺失」与「不可降级的鉴权失败」（CORE-V2-P1A-RESOLVE-AUTH）。
//
// 错误码取既有 `unauthenticated`（`auth.go` 唯一出口，api-schema §2 已登记），
// 不另造 `auth_required`：两个名字表达同一件事就是分诊两义。

func resolveAuthServer(t *testing.T, versions serving.DataVersioner) (*Server, *auth.TokenService) {
	t.Helper()
	agg, err := serving.New(serving.Options{
		Bars:     &fakeBars{},
		Universe: &fakeUniverse{symbols: []string{"600519.SH"}},
		Calendar: fakeCalendar{},
		Versions: versions,
	})
	require.NoError(t, err)
	svc := auth.NewTokenService(auth.Config{JWTSecret: []byte("data-resolve-auth-test")})
	return New(agg, WithAuthorizer(NewAuthorizer(svc))), svc
}

func getResolve(t *testing.T, srv *Server, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, resolveQuery, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)
	return rec
}

// TestResolveAuth_UnauthenticatedIs401WithStableCode：无凭证 ⇒ 401
// `unauthenticated`，且响应体不回显任何凭证材料。
func TestResolveAuth_UnauthenticatedIs401WithStableCode(t *testing.T) {
	srv, _ := resolveAuthServer(t, fakeVersions{})

	rec := getResolve(t, srv, "")
	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())

	var body errorBody
	require.NoError(t, jsonUnmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "unauthenticated", body.Error.Code,
		"401 必须带稳定错误码，core 靠它区分「鉴权失败」与「版本未登记」")
	assert.NotContains(t, strings.ToLower(rec.Body.String()), "bearer")
	assert.NotContains(t, rec.Body.String(), "data-resolve-auth-test")
}

// TestResolveAuth_ServiceTokenIs200：带 service 凭证 ⇒ 200（鉴权不是障碍）。
func TestResolveAuth_ServiceTokenIs200(t *testing.T) {
	srv, svc := resolveAuthServer(t, fakeVersions{})
	token, _, err := svc.IssueTokens(0, "service:core", "service")
	require.NoError(t, err)

	rec := getResolve(t, srv, token)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var body struct {
		Hash     string           `json:"dataset_hash"`
		Metadata serving.Metadata `json:"metadata"`
	}
	require.NoError(t, jsonUnmarshal(rec.Body.Bytes(), &body))
	assert.NotEmpty(t, body.Hash)
	assert.NotEmpty(t, body.Metadata.DataVersion)
}

// TestResolveAuth_UnregisteredVersionIs200WithEmptyDataVersion：没有登记版本
// （store 返回空串）⇒ **200 + 空 `data_version`**，不是 401/404、也不是 409。
// 空版本仍参与 hash（作为空串分量），身份照算，core 见到空串才降级成
// `unregistered` 并保留 run。
func TestResolveAuth_UnregisteredVersionIs200WithEmptyDataVersion(t *testing.T) {
	srv, svc := resolveAuthServer(t, emptyVersion{})
	token, _, err := svc.IssueTokens(0, "service:core", "service")
	require.NoError(t, err)

	rec := getResolve(t, srv, token)
	require.NotEqual(t, http.StatusUnauthorized, rec.Code, "「没有版本」不许用 401 表达")
	require.NotEqual(t, http.StatusNotFound, rec.Code, "「没有版本」不许用 404 表达")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var body struct {
		Hash     string           `json:"dataset_hash"`
		Metadata serving.Metadata `json:"metadata"`
	}
	require.NoError(t, jsonUnmarshal(rec.Body.Bytes(), &body))
	assert.Empty(t, body.Metadata.DataVersion, "未登记版本保持空串语义")
	assert.NotEmpty(t, body.Hash, "缺版本仍要给出数据集身份（core 可降级但不丢 run）")
}
