package sora

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestFlowVNCSubmissionPreservesExactContract(t *testing.T) {
	a := &TaskAdaptor{videoStyle: "flow-vnc", apiKey: "fixture", baseURL: "https://flow.example"}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/videos", strings.NewReader(`{"model":"omni-1.2-flash","prompt":"a lake","duration":10,"resolution":"1080p","aspect_ratio":"16:9"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	info := &relaycommon.RelayInfo{OriginModelName: "omni-1.2-flash", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "omni-1.2-flash"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_123"}}
	require.Nil(t, a.ValidateRequestAndSetAction(ctx, info))
	reader, err := a.BuildRequestBody(ctx, info)
	require.NoError(t, err)
	data, err := io.ReadAll(reader)
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(data, &body))
	require.Equal(t, float64(10), body["seconds"])
	require.Equal(t, "text", body["mode"])
	require.Equal(t, "1080p", body["resolution"])
	require.NotContains(t, body, "duration")
	req := httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	require.NoError(t, a.BuildRequestHeader(ctx, req, info))
	require.Equal(t, "vnc-copy-v1", req.Header.Get("x-flow-video-backend"))
	require.Equal(t, "task_123", req.Header.Get("idempotency-key"))
}

func TestFlowVNCPollNormalizesOnlyMatchingInProgressReceipt(t *testing.T) {
	service.InitHttpClient()
	taskID := "2d67fe28-00fd-4b38-9fdd-874f0e2ae170"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/videos/"+taskID, r.URL.Path)
		require.Equal(t, "Bearer fixture", r.Header.Get("Authorization"))
		require.Equal(t, "huasheng-video-platform/0.1", r.Header.Get("User-Agent"))
		_, _ = io.WriteString(w, `{"id":"`+taskID+`","status":"running","progress":25}`)
	}))
	defer server.Close()
	a := &TaskAdaptor{videoStyle: "flow-vnc"}
	response, err := a.FetchTask(server.URL, "fixture", map[string]any{"task_id": taskID}, "")
	require.NoError(t, err)
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	result, err := a.ParseTaskResult(data)
	require.NoError(t, err)
	require.Equal(t, "IN_PROGRESS", string(result.Status))
}

func TestFlowVNCRejectsOtherVideoModelsAndReferenceInput(t *testing.T) {
	a := &TaskAdaptor{videoStyle: "flow-vnc"}
	for _, body := range []string{
		`{"model":"wan-3.0","prompt":"a lake","duration":10,"resolution":"1080p","aspect_ratio":"16:9"}`,
		`{"model":"omni-1.2-flash","prompt":"a lake","duration":10,"resolution":"1080p","aspect_ratio":"16:9","reference_images":["ref_a"]}`,
	} {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest("POST", "/v1/videos", strings.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
		require.NotNil(t, a.ValidateRequestAndSetAction(ctx, info))
	}
}
