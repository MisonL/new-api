// 通道 D：网关原生搜索 API 路由（方案 v2.4 §3.3/§3.9）。
//
// 挂载顺序固定：RouteTag("relay") → TokenAuth → SearchEndpointRateLimit（独立
// mark SW，必须紧随 TokenAuth）。不挂 Distribute（无 model 请求）；enable_search_api
// 等开关由 handler 按当前配置检查（关闭时 404 JSON，不依赖重启）。
// /v1 前缀已在 web-router 的 isRelayNotFoundPath 内，未注册的搜索路径不会落
// SPA HTML。
package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"

	"github.com/gin-gonic/gin"
)

func SetSearchRouter(router *gin.Engine) {
	searchRouter := router.Group("/v1/search")
	searchRouter.Use(middleware.RouteTag("relay"))
	searchRouter.Use(middleware.TokenAuth())
	searchRouter.Use(middleware.SearchEndpointRateLimit())
	{
		searchRouter.POST("", controller.SearchHandler)
		searchRouter.POST("/platform", controller.SearchPlatformHandler)
		searchRouter.POST("/video", controller.SearchVideoHandler)
		searchRouter.POST("/fetch", controller.SearchFetchHandler)
		searchRouter.GET("/manual", controller.SearchManualHandler)
	}
}
