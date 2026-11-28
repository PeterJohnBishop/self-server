// Package server implements a REST api with Gin framework and Gorilla websocket connection
package server

import "github.com/gin-gonic/gin"

func ServeGin() {
	router := gin.Default()
	router.GET("/ping", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"message": "pong",
		})
	})
	AddWebsocket(router)
	AddWebhookRoutes(router)
	router.Run()
}
