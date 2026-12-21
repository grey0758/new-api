package sora

import (
	"encoding/json"
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGrsaiNativeRequestAndRates(t *testing.T) {
	for _, tc := range []struct {
		model, res string
		seconds    int
		factor     float64
	}{
		{"wan-3.0", "1080p", 30, 4}, {"happywan", "720p", 45, 2}, {"agnes-video-2.5", "2k", 12, 2.3}, {"minimax-h3", "768p", 15, 1.4}, {"minimax-h3", "1080p", 11, 0},
	} {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		payload := fmt.Sprintf(`{"model":%q,"prompt":"a lake","duration":%d,"resolution":%q,"firstFrame":"https://example.com/1.png","lastFrame":"https://example.com/2.png","replyType":"json"}`, tc.model, tc.seconds, tc.res)
		ctx.Request = httptest.NewRequest("POST", "/v1/videos", strings.NewReader(payload))
		ctx.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{TaskRelayInfo: &relaycommon.TaskRelayInfo{}, ChannelMeta: &relaycommon.ChannelMeta{}}
		a := &TaskAdaptor{videoStyle: "grsai", baseURL: "https://grsaiapi.com"}
		err := a.ValidateRequestAndSetAction(ctx, info)
		if tc.factor == 0 {
			require.NotNil(t, err)
			continue
		}
		require.Nil(t, err)
		ratios := a.EstimateBilling(ctx, info)
		require.Equal(t, tc.factor, ratios["resolution"])
		require.Equal(t, float64(tc.seconds), ratios["seconds"])
		reader, e := a.BuildRequestBody(ctx, info)
		require.NoError(t, e)
		var native grsaiRequest
		require.NoError(t, json.NewDecoder(reader).Decode(&native))
		require.Equal(t, "async", native.ReplyType)
		require.NotEmpty(t, native.LastFrame)
		uri, e := a.BuildRequestURL(info)
		require.NoError(t, e)
		require.Equal(t, "https://grsaiapi.com/v1/api/generate", uri)
	}
}
func TestGrsaiPollChecksIdentityAndTerminalFailure(t *testing.T) {
	service.InitHttpClient()
	a := &TaskAdaptor{videoStyle: "grsai"}
	for _, tc := range []struct {
		status int
		body   string
		valid  bool
	}{
		{200, `{"id":"another","status":"failed"}`, false}, {503, `{"id":"test-id","status":"failed"}`, false}, {400, `{"status":"failed","error":"apikey error"}`, false}, {200, `{"id":"test-id","status":"succeeded","results":[]}`, false}, {400, `{"id":"test-id","status":"failed","error":"policy"}`, true},
		{400, `{"id":"test-id","status":"violation","error":"policy"}`, true},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "GET", r.Method)
			require.Equal(t, "test-id", r.URL.Query().Get("id"))
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		}))
		resp, err := a.fetchGrsai(server.URL, "fixture", "test-id", "", false)
		server.Close()
		if !tc.valid {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		data, e := io.ReadAll(resp.Body)
		resp.Body.Close()
		require.NoError(t, e)
		result, e := a.ParseTaskResult(data)
		require.NoError(t, e)
		require.EqualValues(t, model.TaskStatusFailure, result.Status)
	}
}
func TestGrsaiReferenceSecondsUseSubmittedPrice(t *testing.T) {
	a := &TaskAdaptor{videoStyle: "grsai"}
	task := &model.Task{Quota: 100, Data: json.RawMessage(`{"grsai_video":true,"grsai_input_seconds":3}`)}
	task.PrivateData.BillingContext = &model.TaskBillingContext{ModelPrice: 0.2, GroupRatio: 1, OtherRatios: map[string]float64{"resolution": 2}, HasVideoReference: true}
	require.Equal(t, 100+int(1.2*common.QuotaPerUnit), a.AdjustBillingOnComplete(task, nil))
}

func TestGrsaiPollBeforeFirstUpdateAndStaleFailure(t *testing.T) {
	task := model.Task{TaskID: "local", Status: model.TaskStatusNotStart}
	task.SetData(grsaiVideoStatus{Grsai: true})
	a := &TaskAdaptor{}
	body, err := a.ConvertToOpenAIVideo(&task)
	require.NoError(t, err)
	parsed, err := a.ParseTaskResult(body)
	require.NoError(t, err)
	require.Equal(t, string(model.TaskStatusQueued), parsed.Status)
	task.Group = "studio-video-official"
	task.Status = model.TaskStatusFailure
	task.FailReason = "private"
	task.Data = []byte(`{"status":"queued","task_id":"provider-id"}`)
	body, err = a.ConvertToOpenAIVideo(&task)
	require.NoError(t, err)
	require.NotContains(t, string(body), "provider-id")
	require.NotContains(t, string(body), "private")
	parsed, err = a.ParseTaskResult(body)
	require.NoError(t, err)
	require.Equal(t, string(model.TaskStatusFailure), parsed.Status)
}
