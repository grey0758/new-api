package sora

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/require"
)

func TestOmniDelivery(t *testing.T) {
	service.InitHttpClient()
	const prefix = `{"id":"job-123","object":"video","model":"omni-1.2-flash",`
	for _, tc := range []struct {
		name, body  string
		age         int64
		httpCode    int
		state, code string
	}{
		{"terminal with error", prefix + `"status":"unknown","stage":"submit","error":{"code":"video_browser_base_wait_timeout","message":"private"},"seconds":13}`, 1131, 200, "FAILURE", "flow_generation_timeout"},
		{"other terminal", prefix + `"status":"unknown","error":{"code":"private"}}`, 50, 200, "FAILURE", "flow_result_unconfirmed"},
		{"queued", prefix + `"status":"queued"}`, 42, 200, "IN_PROGRESS", ""},
		{"running", prefix + `"status":"running"}`, 1760, 200, "IN_PROGRESS", ""},
		{"deadline", prefix + `"status":"running"}`, 1800, 200, "FAILURE", "flow_delivery_timeout"},
		{"unavailable", "unavailable", 111, 503, "", ""},
		{"expired offline", "unavailable", 1810, 503, "FAILURE", "flow_delivery_timeout"},
		{"ambiguous", prefix + `"status":"unknown"}`, 35, 200, "", ""},
		{"non-flow", `{"id":"job-123","model":"test","object":"video","status":"unknown","error":{"code":"TimeoutError"}}`, 111, 200, "", ""},
		{"mismatch", `{"id":"job-124","status":"failed"}`, 112, 200, "", ""},
		{"conflict", prefix + `"status":"failed","task_id":"job-124"}`, 110, 200, "", ""},
		{"failed without message", prefix + `"status":"failed","error":{"code":"private"}}`, 16, 200, "FAILURE", "flow_delivery_failed"},
		{"unknown state", prefix + `"status":"other"}`, 63, 200, "", ""},
		{"missing receipt", "", 64, 200, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/v1/videos/job-123" {
					t.Error("unexpected request")
				}
				w.WriteHeader(tc.httpCode)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			a := TaskAdaptor{videoStyle: "flow-vnc"}
			resp, err := a.FetchTask(server.URL, "fixture", map[string]any{"task_id": "job-123", "flow_model": "omni-1.2-flash", "flow_submitted": time.Now().Unix() - tc.age}, "")
			if tc.state == "" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			defer resp.Body.Close()
			raw, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			result, err := a.ParseTaskResult(raw)
			require.NoError(t, err)
			require.Equal(t, tc.state, string(result.Status))
			if tc.code != "" {
				require.NotEmpty(t, result.Reason)
				require.NotContains(t, string(raw), "private")
				var got responseTask
				require.NoError(t, common.Unmarshal(raw, &got))
				require.Equal(t, "failed", got.Status)
				require.Equal(t, tc.code, got.Error.Code)
				require.Equal(t, 100, got.Progress)
			}
		})
	}
}

func TestOmniFailedDoesNotPublishStaleProgress(t *testing.T) {
	a := TaskAdaptor{}
	task := model.Task{TaskID: "public", Status: model.TaskStatusFailure, Data: []byte(`{"status":"in_progress","id":"private"}`)}
	task.Properties.UpstreamModelName = "omni-1.2-flash"
	b, err := a.ConvertToOpenAIVideo(&task)
	require.NoError(t, err)
	require.Contains(t, string(b), `"status":"failed"`)
	require.NotContains(t, string(b), "private")
}
