package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const xiaoshengSelfCheckPath = "/api/user/self"
const xiaoshengSelfCheckHeader = "X-Xiaosheng-Self-Check"

// XiaoshengAPIRateLimit excludes only authenticated calls from the Xiaosheng
// bridge. UserAuth still runs on the original route and validates the user.
func XiaoshengAPIRateLimit() gin.HandlerFunc {
	normal := GlobalAPIRateLimit()
	key, err := os.ReadFile(filepath.Join("/data", "xiaosheng-self-check.key"))
	if err != nil || len(key) != sha256.Size {
		return normal
	}
	return xiaoshengAPIRateLimit(normal, key, time.Now)
}

func xiaoshengAPIRateLimit(normal gin.HandlerFunc, key []byte, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		r := c.Request
		if c.FullPath() == xiaoshengSelfCheckPath && validXiaoshengSelfCheck(r, key, now()) {
			c.Next()
			return
		}
		normal(c)
	}
}

func validXiaoshengSelfCheck(r *http.Request, key []byte, now time.Time) bool {
	if r.Method != http.MethodGet || r.URL.EscapedPath() != xiaoshengSelfCheckPath || r.URL.RawQuery != "" {
		return false
	}
	timestamp, proof, ok := strings.Cut(r.Header.Get(xiaoshengSelfCheckHeader), ".")
	if !ok || len(timestamp) != 10 || len(proof) != sha256.Size*2 {
		return false
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || seconds < now.Unix()-15 || seconds > now.Unix()+2 {
		return false
	}
	signature, err := hex.DecodeString(proof)
	if err != nil {
		return false
	}
	id := r.Header.Get("New-Api-User")
	cookie := r.Header.Get("Cookie")
	token := r.Header.Get("Authorization")
	if id == "" || (cookie == "") == (token == "") {
		return false
	}
	mac := hmac.New(sha256.New, key)
	message := strings.Join([]string{"v1", timestamp, r.Method, xiaoshengSelfCheckPath, id, cookie, token}, "\n")
	mac.Write([]byte(message))
	return hmac.Equal(signature, mac.Sum(nil))
}
