package transport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/source"
)

// buildGrantOpener 是下载处理器需要的最小能力；*source.Service 实现它，测试可替换。
type buildGrantOpener interface {
	OpenBuildGrant(ctx context.Context, id, token string) (io.ReadCloser, source.BuildGrant, error)
}

// BuildGrantHandler 仅挂载于同一 HTTPS 站点的传输入口，不经过浏览器会话或普通 API Bearer。
// 只读取 Authorization 中的受限令牌，拒绝查询串和 Range，不泄漏任务或主机路径。
func BuildGrantHandler(service buildGrantOpener) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /transfer/build-grants/{grant}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") || r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Range") != "" {
			http.Error(w, "源码授权无效", http.StatusUnauthorized)
			return
		}
		reader, grant, err := service.OpenBuildGrant(r.Context(), r.PathValue("grant"), strings.TrimPrefix(auth[0], "Bearer "))
		if err != nil {
			// 源码存放在网络存储里，存储故障与授权失败要分开：503 表示暂时不可用，不会让构建被
			// “授权无效”误导排障；授权失败、过期、撤销一律 401，不区分原因。
			if errors.Is(err, source.ErrUnavailable) {
				http.Error(w, "源码存储不可用", http.StatusServiceUnavailable)
				return
			}
			http.Error(w, "源码授权无效或不可用", http.StatusUnauthorized)
			return
		}
		defer reader.Close()
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute)); err != nil {
			http.Error(w, "传输服务不可用", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Length", strconv.FormatInt(grant.Size, 10))
		w.Header().Set("X-Source-SHA256", grant.SHA256)
		_, _ = io.CopyN(w, reader, grant.Size)
	})
	return mux
}
