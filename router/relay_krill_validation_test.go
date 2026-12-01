package router

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestKrillResponsesToolValidationPreservesBadRequest(t *testing.T) {
	const (
		centralURL = "http://sub2api-krill:8080"
		modelName  = "gpt-4o-mini"
		tokenKey   = "krillvalidationfixture"
		callID     = "function_call_output requires call_id on HTTP requests; continuation via previous_response_id is only supported on Responses WebSocket v2"
		references = "function_call_output requires item_reference ids matching each call_id on HTTP requests; continuation via previous_response_id is only supported on Responses WebSocket v2"
		private    = "unrelated upstream validation details"
	)
	for _, tc := range []struct {
		name        string
		baseURL     string
		channelID   int
		message     string
		wantStatus  int
		wantMessage bool
	}{
		{"84 missing call ID", centralURL, 84, callID, 400, true},
		{"85 missing matching references", centralURL, 85, references, 400, true},
		{"unrelated Krill error", centralURL, 85, private, 503, false},
		{"unrelated provider", "https://other.invalid", 85, callID, 503, false},
		{"direct 47 missing call ID", "https://api.kbsfdxc.net/codex", 47, callID, 400, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupRelayRouterTestDB(t)
			primary := createRelayTestChannel(t, "krill-validation", tc.baseURL, 100, 100, modelName)
			moveRelayReselectFixtureChannel(t, primary, tc.channelID)
			require.NoError(t, model.DB.Model(primary).Update("status_code_mapping", `{"400":"503"}`).Error)
			createRelayTestChannel(t, "backup-validation", "https://backup.invalid", 10, 100, modelName)
			createRelayTestUserAndToken(t, 1, tokenKey)

			var attempts []string
			client := service.GetHttpClient()
			priorTransport := client.Transport
			t.Cleanup(func() { client.Transport = priorTransport })
			client.Transport = krillFixtureTransport(func(req *http.Request) (*http.Response, error) {
				attempts = append(attempts, req.URL.String())
				body := fmt.Sprintf(`{"error":{"type":"invalid_request_error","message":%q}}`, tc.message)
				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			})

			engine := gin.New()
			engine.Use(middleware.RequestId())
			SetRelayRouter(engine)
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(
				`{"model":"gpt-4o-mini","input":[{"type":"function_call_output","output":"fixture"}],"stream":true}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer sk-"+tokenKey)
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, req)

			require.Eventually(t, func() bool {
				var user model.User
				var token model.Token
				return model.DB.First(&user, 1).Error == nil && user.Quota == 1000000 &&
					model.DB.Where("user_id = ?", user.Id).First(&token).Error == nil && token.RemainQuota == 1000000
			}, 3*time.Second, 10*time.Millisecond)
			require.Equal(t, []string{tc.baseURL + "/v1/responses"}, attempts)
			require.Equal(t, tc.wantStatus, response.Code, response.Body.String())
			if tc.wantMessage {
				require.Contains(t, response.Body.String(), tc.message)
				require.Contains(t, response.Body.String(), `"type":"invalid_request_error"`)
			} else {
				require.NotContains(t, response.Body.String(), tc.message)
			}
			var charges int64
			require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("request_id = ? AND type = ?",
				response.Header().Get(common.RequestIdKey), model.LogTypeConsume).Count(&charges).Error)
			require.Zero(t, charges)
		})
	}
}
