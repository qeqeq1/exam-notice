// Package webui 把后台前端产物打进二进制。
//
// dist 由 web 目录构建产生（npm run build），构建脚本会把结果拷到这里。
// 没有构建过前端时，dist 里只有一个提示页，服务仍可正常启动，只是 /admin/ 打开是说明文字。
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:dist
var dist embed.FS

// Handler 返回后台页面的处理器。prefix 形如 /exam/admin。
// 前端用 hash 路由，静态资源用相对路径，因此这里不需要为每个子路由做回退。
func Handler(prefix string) http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return http.NotFoundHandler()
	}
	files := http.FileServer(http.FS(sub))
	return http.StripPrefix(prefix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(sub, p); err != nil {
			// 未知路径回退到首页，交给前端路由处理。
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}
		// 前端产物文件名带哈希，可以长缓存；index.html 必须每次回源。
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	}))
}

// Built 返回前端产物是否已经构建过。
func Built() bool {
	_, err := fs.Stat(dist, "dist/index.html")
	if err != nil {
		return false
	}
	raw, err := fs.ReadFile(dist, "dist/index.html")
	if err != nil {
		return false
	}
	return !strings.Contains(string(raw), "未构建后台前端")
}
