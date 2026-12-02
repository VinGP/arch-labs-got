package router

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"arch-labs/internal/facade/sharding"
)

type ShardsRequest struct {
	Shards []string `json:"shards"`
}

func Admin(shards *sharding.Router) http.Handler {
	engine := gin.New()
	engine.Use(gin.Recovery())
	engine.GET("/admin/shards", func(c *gin.Context) { c.JSON(200, shards.Topology()) })
	engine.PUT("/admin/shards", func(c *gin.Context) {
		var request ShardsRequest
		decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
		if err := decoder.Decode(&request); err != nil {
			c.JSON(400, ErrorResponse{"Нужен объект с массивом shards"})
			return
		}
		if decoder.Decode(&struct{}{}) != io.EOF {
			c.JSON(400, ErrorResponse{"Лишние данные после JSON"})
			return
		}
		if err := shards.Rebalance(c.Request.Context(), request.Shards); err != nil {
			respondError(c, err)
			return
		}
		c.JSON(200, shards.Topology())
	})
	return engine
}
