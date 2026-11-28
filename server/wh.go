package server

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// Default n8n destination on internal Docker network
var defaultTargetBase = getEnv("DEFAULT_N8N_WEBHOOK", "http://n8n:5678")

// Restrict arbitrary SSRF targets when ?target= is used
var allowedForwardHosts = map[string]bool{
	"n8n":                  true,
	"n8n.peterjbishop.dev": true,
	"api.peterjbishop.dev": true,
	"localhost":            true,
	"127.0.0.1":            true,
}

var forwardClient = &http.Client{
	Timeout: 15 * time.Second,
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// hookInspectHandler logs headers, query params, and the raw payload without forwarding anywhere.
func hookInspectHandler(c *gin.Context) {
	rawBody, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read request body"})
		return
	}

	log.Printf("[HOOK INSPECT] %s %s | Content-Type: %s | Bytes: %d\nHeaders: %v\nPayload: %s",
		c.Request.Method,
		c.Request.URL.RequestURI(),
		c.GetHeader("Content-Type"),
		len(rawBody),
		c.Request.Header,
		string(rawBody),
	)

	c.JSON(http.StatusOK, gin.H{
		"inspected": true,
		"forwarded": false,
		"method":    c.Request.Method,
		"path":      c.Request.URL.Path,
		"bytes":     len(rawBody),
	})
}

// webhookProxyHandler logs the payload and forwards /webhook/*path and /webhook-test/*path to n8n.
func webhookProxyHandler(c *gin.Context) {
	rawBody, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read request body"})
		return
	}

	targetParam := c.Query("target")
	var destURL *url.URL

	if targetParam != "" {
		parsed, err := url.Parse(targetParam)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid target URL"})
			return
		}
		if !allowedForwardHosts[parsed.Hostname()] {
			c.JSON(http.StatusForbidden, gin.H{"error": "target host not in allowlist"})
			return
		}
		destURL = parsed
	} else {
		// Preserve the full incoming path (/webhook/resend or /webhook-test/resend)
		parsed, err := url.Parse(strings.TrimRight(defaultTargetBase, "/") + c.Request.URL.Path)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "invalid default target"})
			return
		}
		destURL = parsed
	}

	// Preserve any original query params (excluding "target")
	q := destURL.Query()
	for k, vals := range c.Request.URL.Query() {
		if k == "target" {
			continue
		}
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	destURL.RawQuery = q.Encode()

	log.Printf("[WEBHOOK FORWARD] %s -> %s | Content-Type: %s | Bytes: %d\nPayload: %s",
		c.Request.Method,
		destURL.String(),
		c.GetHeader("Content-Type"),
		len(rawBody),
		string(rawBody),
	)

	req, err := http.NewRequestWithContext(c.Request.Context(), c.Request.Method, destURL.String(), bytes.NewReader(rawBody))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to build upstream request"})
		return
	}

	for key, values := range c.Request.Header {
		if strings.EqualFold(key, "Host") || strings.EqualFold(key, "Content-Length") || strings.EqualFold(key, "Connection") {
			continue
		}
		for _, val := range values {
			req.Header.Add(key, val)
		}
	}

	resp, err := forwardClient.Do(req)
	if err != nil {
		log.Printf("[WEBHOOK FORWARD ERROR] %v", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "upstream forward failed", "details": err.Error()})
		return
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		c.Header("Content-Type", ct)
	}
	c.Data(resp.StatusCode, resp.Header.Get("Content-Type"), respBody)
}

func AddWebhookRoutes(r *gin.Engine) {
	// Inspect-only endpoints (logs headers & payload, returns 200 OK without forwarding)
	r.Any("/hook", hookInspectHandler)
	r.Any("/hook/*path", hookInspectHandler)

	// https://api.peterjbishop.dev/webhook/resend -> http://n8n:5678/webhook/resend
	r.Any("/webhook/*path", webhookProxyHandler)

	// https://api.peterjbishop.dev/webhook-test/resend -> http://n8n:5678/webhook-test/resend
	r.Any("/webhook-test/*path", webhookProxyHandler)
}
