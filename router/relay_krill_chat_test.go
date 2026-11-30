package router

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestKrillChatReasoningEffort(t *testing.T) {
	const (
		central = "http://sub2api-krill:8080"
		direct  = "https://api.kbsfdxc.net/codex"
		modelID = "gpt-6.1-sol"
		token   = "krillchatfixture"
		done    = "data: {\"id\":\"chatcmpl-fixture\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-6.1-sol\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":null}]}\n\n" +
			"data: {\"id\":\"chatcmpl-fixture\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-6.1-sol\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":3,\"total_tokens\":15}}\n\n" +
			"data: [DONE]\n\n"
	)
	for _, tc := range []struct {
		name        string
		id          int
		base        string
		passThrough bool
		model       string
		input       string
		want        string
	}{
		{"84 passthrough explicit none", 84, central, true, modelID, "none", "low"},
		{"85 converted explicit none", 85, central, false, modelID, "none", "low"},
		{"85 preserves high", 85, central, true, modelID, "high", "high"},
		{"85 preserves absent", 85, central, true, modelID, "", ""},
		{"other model preserves none", 84, central, true, "gpt-4o-mini", "none", "none"},
		{"other provider preserves none", 84, "https://other.invalid", true, modelID, "none", "none"},
		{"direct 47 preserves none", 47, direct, true, modelID, "none", "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupRelayRouterTestDB(t)
			primary := createRelayTestChannel(t, "krill-chat-fixture", tc.base, 100, 100, tc.model)
			moveRelayReselectFixtureChannel(t, primary, tc.id)
			if tc.passThrough {
				require.NoError(t, model.DB.Model(primary).Update("setting", `{"pass_through_body_enabled":true}`).Error)
			}
			createRelayTestUserAndToken(t, 1, token)
			engine := gin.New()
			engine.Use(middleware.RequestId())
			SetRelayRouter(engine)

			client := service.GetHttpClient()
			prior := client.Transport
			t.Cleanup(func() { client.Transport = prior })
			var observed []byte
			var attempts int
			client.Transport = krillFixtureTransport(func(req *http.Request) (*http.Response, error) {
				attempts++
				require.Equal(t, tc.base+"/v1/chat/completions", req.URL.String())
				var err error
				observed, err = io.ReadAll(req.Body)
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}},
					Body: io.NopCloser(strings.NewReader(done))}, err
			})

			var payload = map[string]any{"model": tc.model, "messages": []map[string]string{{"role": "user", "content": "fixture"}}, "stream": true}
			if tc.input != "" {
				payload["reasoning_effort"] = tc.input
			}
			requestBody, err := common.Marshal(payload)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(requestBody)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer sk-"+token)
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, req)

			require.Equal(t, 200, response.Code, response.Body.String())
			require.Contains(t, response.Body.String(), "[DONE]")
			require.Equal(t, 1, attempts)
			if tc.want == "" {
				delete(payload, "reasoning_effort")
			} else {
				payload["reasoning_effort"] = tc.want
			}
			if tc.passThrough {
				expected, err := common.Marshal(payload)
				require.NoError(t, err)
				require.JSONEq(t, string(expected), string(observed))
			} else {
				var sent map[string]any
				require.NoError(t, common.Unmarshal(observed, &sent))
				require.Equal(t, tc.want, sent["reasoning_effort"])
			}
		})
	}
}
