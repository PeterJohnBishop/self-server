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

// Default n8n destination
var defaultTargetBase = getEnv("DEFAULT_N8N_WEBHOOK", "http://n8n:5678/webhook")

// Restrict arbitrary SSRF targets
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

func webhookProxyHandler(c *gin.Context) {
	// Read raw body once so signatures remain intact when forwarded
	rawBody, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read request body"})
		return
	}

	// Determine destination URL
	// Option A: Explicit ?target=https://n8n.peterjbishop.dev/webhook/my-flow
	// Option B: Default n8n base + wildcard path (/hook/resend -> http://n8n:5678/webhook/resend)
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
		subPath := c.Param("path") // includes leading slash, e.g., "/resend"
		parsed, err := url.Parse(strings.TrimRight(defaultTargetBase, "/") + subPath)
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

	// Intercept / Inspect Payload
	log.Printf("[WEBHOOK INTERCEPT] %s -> %s | Content-Type: %s | Bytes: %d\nPayload: %s",
		c.Request.Method,
		destURL.String(),
		c.GetHeader("Content-Type"),
		len(rawBody),
		string(rawBody),
	)

	// Optional: If ?intercept_only=true is passed, capture and return 200 without forwarding to n8n
	if c.Query("intercept_only") == "true" {
		c.JSON(http.StatusOK, gin.H{
			"intercepted": true,
			"forwarded":   false,
			"bytes":       len(rawBody),
		})
		return
	}

	// Build upstream request with original headers and raw body
	req, err := http.NewRequestWithContext(c.Request.Context(), c.Request.Method, destURL.String(), bytes.NewReader(rawBody))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to build upstream request"})
		return
	}

	for key, values := range c.Request.Header {
		// Skip hop-by-hop headers; let Go's http.Client set Host and Content-Length
		if strings.EqualFold(key, "Host") || strings.EqualFold(key, "Content-Length") || strings.EqualFold(key, "Connection") {
			continue
		}
		for _, val := range values {
			req.Header.Add(key, val)
		}
	}

	// 5. Execute forward request and relay n8n's exact status & response body back to the provider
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
	// https://api.peterjbishop.dev/webhook/resend -> http://n8n:5678/webhook/resend
	r.Any("/webhook/*path", webhookProxyHandler)

	// https://api.peterjbishop.dev/webhook-test/resend -> http://n8n:5678/webhook-test/resend
	r.Any("/webhook-test/*path", func(c *gin.Context) {
		c.Request.URL.Path = "/webhook-test" + c.Param("path")
		webhookProxyHandler(c)
	})
}
