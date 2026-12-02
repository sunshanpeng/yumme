package transport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/domains/source"
)

type fakeGrantOpener struct {
	err  error
	data string
}

func (f fakeGrantOpener) OpenBuildGrant(context.Context, string, string) (io.ReadCloser, source.BuildGrant, error) {
	if f.err != nil {
		return nil, source.BuildGrant{}, f.err
	}
	return io.NopCloser(strings.NewReader(f.data)), source.BuildGrant{Size: int64(len(f.data)), SHA256: "digest"}, nil
}

// grantResponse 记录响应，并支持处理器设置的写截止时间（httptest.ResponseRecorder 不支持，
// 处理器会把它当作传输服务不可用）。
type grantResponse struct {
	*httptest.ResponseRecorder
}

func (grantResponse) SetWriteDeadline(time.Time) error { return nil }

func requestBuildGrant(t *testing.T, opener buildGrantOpener) grantResponse {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/transfer/build-grants/grant-id", nil)
	request.Header.Set("Authorization", "Bearer token")
	recorder := grantResponse{httptest.NewRecorder()}
	BuildGrantHandler(opener).ServeHTTP(recorder, request)
	return recorder
}

// 源码存放在网络存储里：存储故障必须与授权失败区分开，构建才能得到可操作的失败原因，
// 而不是被“授权无效”误导；授权类失败仍然统一返回 401，不泄露具体原因。
func TestBuildGrantHandlerSeparatesStorageFailureFromAuthorizationFailure(t *testing.T) {
	for _, test := range []struct {
		name   string
		err    error
		status int
	}{
		{"存储不可用", source.ErrUnavailable, http.StatusServiceUnavailable},
		{"授权无效", authorization.ErrUnauthenticated, http.StatusUnauthorized},
		{"授权记录不存在", authorization.ErrNotFound, http.StatusUnauthorized},
		{"客户端已取消", context.Canceled, http.StatusUnauthorized},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := requestBuildGrant(t, fakeGrantOpener{err: test.err})
			if recorder.Code != test.status {
				t.Fatalf("状态码=%d，期待 %d", recorder.Code, test.status)
			}
			if strings.Contains(recorder.Body.String(), test.err.Error()) && !errors.Is(test.err, source.ErrUnavailable) {
				t.Fatalf("响应不得带出内部错误文本: %q", recorder.Body.String())
			}
		})
	}
	ok := requestBuildGrant(t, fakeGrantOpener{data: "archive-bytes"})
	if ok.Code != http.StatusOK || ok.Body.String() != "archive-bytes" || ok.Header().Get("X-Source-SHA256") != "digest" {
		t.Fatalf("正常下载=%d %q", ok.Code, ok.Body.String())
	}
}
