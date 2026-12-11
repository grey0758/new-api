package middleware

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestXiaoshengSelfCheckUsesScopedRateLimitException(t *testing.T) {
	key := bytes.Repeat([]byte{0x35}, sha256.Size)
	now := time.Unix(1796982000, 0)
	r := gin.New()
	r.Use(xiaoshengAPIRateLimit(func(c *gin.Context) { c.AbortWithStatus(http.StatusTooManyRequests) }, key, func() time.Time { return now }))
	verifyUser := func(c *gin.Context) {
		if c.GetHeader("New-Api-User") != "42" {
			c.AbortWithStatus(http.StatusUnauthorized)
		}
	}
	ok := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	r.GET(xiaoshengSelfCheckPath, verifyUser, ok)
	r.PUT(xiaoshengSelfCheckPath, verifyUser, ok)
	r.GET("/api/status", ok)

	request := func(method, path, id, cookie, authorization string, issued time.Time, signed bool) *http.Request {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("New-Api-User", id)
		req.Header.Set("Cookie", cookie)
		req.Header.Set("Authorization", authorization)
		if signed {
			ts := strconv.FormatInt(issued.Unix(), 10)
			mac := hmac.New(sha256.New, key)
			mac.Write([]byte(strings.Join([]string{"v1", ts, method, xiaoshengSelfCheckPath, id, cookie, authorization}, "\n")))
			req.Header.Set(xiaoshengSelfCheckHeader, ts+"."+hex.EncodeToString(mac.Sum(nil)))
		}
		return req
	}
	for _, sample := range []struct {
		name string
		req  *http.Request
		want int
	}{
		{"cookie", request("GET", xiaoshengSelfCheckPath, "42", "session=test", "", now, true), 204},
		{"token", request("GET", xiaoshengSelfCheckPath, "42", "", "test-token", now, true), 204},
		{"signed wrong user", request("GET", xiaoshengSelfCheckPath, "43", "", "test-token", now, true), 401},
		{"public self", request("GET", xiaoshengSelfCheckPath, "42", "", "test-token", now, false), 429},
		{"no credentials", request("GET", xiaoshengSelfCheckPath, "42", "", "", now, true), 429},
		{"write", request("PUT", xiaoshengSelfCheckPath, "42", "", "test-token", now, true), 429},
		{"unrelated API", request("GET", "/api/status", "42", "", "test-token", now, true), 429},
		{"expired", request("GET", xiaoshengSelfCheckPath, "42", "", "test-token", now.Add(-16*time.Second), true), 429},
		{"future", request("GET", xiaoshengSelfCheckPath, "42", "", "test-token", now.Add(3*time.Second), true), 429},
		{"query", request("GET", xiaoshengSelfCheckPath+"?extra=true", "42", "", "test-token", now, true), 429},
	} {
		t.Run(sample.name, func(t *testing.T) {
			res := httptest.NewRecorder()
			r.ServeHTTP(res, sample.req)
			if res.Code != sample.want {
				t.Fatalf("status %d, want %d", res.Code, sample.want)
			}
		})
	}

	for _, header := range []string{"New-Api-User", "Cookie", xiaoshengSelfCheckHeader} {
		req := request("GET", xiaoshengSelfCheckPath, "42", "session=test", "", now, true)
		req.Header.Set(header, "changed")
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		if res.Code != 429 {
			t.Fatalf("modified %s status %d, want 429", header, res.Code)
		}
	}
}
