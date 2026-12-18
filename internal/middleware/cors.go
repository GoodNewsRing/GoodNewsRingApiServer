package middleware

import (
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

// allowOrigins 把 CORS_ORIGIN 按逗号拆成列表。一个后端常被多个地址打开
// （localhost、局域网 IP、隧道域名），只写第一个会让其余来源全部 403。
func allowOrigins(raw string) []string {
	out := make([]string, 0, 4)
	for _, part := range strings.Split(raw, ",") {
		if origin := strings.TrimSpace(part); origin != "" {
			out = append(out, origin)
		}
	}
	return out
}

func CORSMiddleware() gin.HandlerFunc {
	return cors.New(cors.Config{
		AllowOrigins:     allowOrigins(config.AppConfig.CorsOrigin),
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Length", "Content-Type", "Authorization", "X-API-Token"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
	})
} 