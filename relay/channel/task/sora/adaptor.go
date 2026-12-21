package sora

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	taskcommon "github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/pkg/errors"
	"github.com/tidwall/sjson"
)

// ============================
// Request / Response structures
// ============================

type ContentItem struct {
	Type     string    `json:"type"`                // "text" or "image_url"
	Text     string    `json:"text,omitempty"`      // for text type
	ImageURL *ImageURL `json:"image_url,omitempty"` // for image_url type
}

type ImageURL struct {
	URL string `json:"url"`
}

type responseTask struct {
	ID                 string          `json:"id"`
	TaskID             string          `json:"task_id,omitempty"` //兼容旧接口
	Object             string          `json:"object"`
	Model              string          `json:"model"`
	Status             string          `json:"status"`
	Progress           int             `json:"progress"`
	CreatedAt          int64           `json:"created_at"`
	CompletedAt        int64           `json:"completed_at,omitempty"`
	ExpiresAt          int64           `json:"expires_at,omitempty"`
	Seconds            json.RawMessage `json:"seconds,omitempty"`
	Size               string          `json:"size,omitempty"`
	VideoURL           string          `json:"video_url,omitempty"`
	RemixedFromVideoID string          `json:"remixed_from_video_id,omitempty"`
	Error              *struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	} `json:"error,omitempty"`
}

// ============================
// Adaptor implementation
// ============================

type TaskAdaptor struct {
	taskcommon.BaseBilling
	ChannelType int
	apiKey      string
	baseURL     string
	videoStyle  string
}

func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.ChannelType = info.ChannelType
	a.baseURL = info.ChannelBaseUrl
	a.apiKey = info.ApiKey
	a.videoStyle = strings.ToLower(strings.TrimSpace(info.ChannelOtherSettings.VideoAPIStyle))
}

func validateRemixRequest(c *gin.Context) *dto.TaskError {
	var req relaycommon.TaskSubmitReq
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return service.TaskErrorWrapperLocal(fmt.Errorf("field prompt is required"), "invalid_request", http.StatusBadRequest)
	}
	// 存储原始请求到 context，与 ValidateMultipartDirect 路径保持一致
	c.Set("task_request", req)
	return nil
}

func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) (taskErr *dto.TaskError) {
	if info.Action == constant.TaskActionRemix {
		if a.videoStyle == "grsai" || a.videoStyle == "flow-vnc" {
			return service.TaskErrorWrapperLocal(fmt.Errorf("this video channel does not support remix"), "invalid_request", http.StatusBadRequest)
		}
		return validateRemixRequest(c)
	}
	if taskErr = relaycommon.ValidateMultipartDirect(c, info); taskErr != nil {
		return taskErr
	}
	if a.videoStyle == "grsai" {
		return a.validateGrsai(c)
	}
	if a.videoStyle == "flow-vnc" {
		var body map[string]any
		if err := common.UnmarshalBodyReusable(c, &body); err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		for field := range body {
			switch field {
			case "model", "prompt", "duration", "resolution", "aspect_ratio", "images":
			default:
				return service.TaskErrorWrapperLocal(fmt.Errorf("unsupported Flow Omni field"), "invalid_request", http.StatusBadRequest)
			}
		}
		if body["model"] != "omni-1.1-flash" && body["model"] != "omni-1.2-flash" {
			return service.TaskErrorWrapperLocal(fmt.Errorf("unsupported Flow Omni model"), "invalid_request", http.StatusBadRequest)
		}
		if _, err := flowReferences(body); err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if body["resolution"] != "1080p" || body["aspect_ratio"] != "16:9" && body["aspect_ratio"] != "9:16" {
			return service.TaskErrorWrapperLocal(fmt.Errorf("unsupported Flow Omni resolution or aspect"), "invalid_request", http.StatusBadRequest)
		}
		seconds, ok := body["duration"].(float64)
		if !ok || seconds != float64(int(seconds)) || seconds < 3 || seconds > 15 ||
			(body["model"] == "omni-1.1-flash" && (seconds != 10 || body["aspect_ratio"] != "16:9")) {
			return service.TaskErrorWrapperLocal(fmt.Errorf("unsupported Flow Omni duration or aspect"), "invalid_request", http.StatusBadRequest)
		}
	}
	if a.isGrokVideoAPI() {
		return a.validateGrokVideoRequest(c)
	}
	return nil
}

// EstimateBilling 根据用户请求的 seconds 和 size 计算 OtherRatios。
func (a *TaskAdaptor) EstimateBilling(c *gin.Context, info *relaycommon.RelayInfo) map[string]float64 {
	if a.videoStyle == "grsai" {
		p := c.MustGet("grsai_video_request").(grsaiRequest)
		spec := grsaiModels[p.Model]
		return map[string]float64{"seconds": float64(p.Duration), "resolution": float64(spec.rates[p.Resolution]) / float64(spec.rates[spec.base])}
	}
	if a.isGrokVideoAPI() {
		// 固定时长公开模型已把完整任务价格写入 ModelPrice，不再按秒二次相乘。
		return nil
	}
	// remix 路径的 OtherRatios 已在 ResolveOriginTask 中设置
	if info.Action == constant.TaskActionRemix {
		return nil
	}

	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil
	}

	seconds, _ := strconv.Atoi(req.Seconds)
	if seconds == 0 {
		seconds = req.Duration
	}
	if seconds <= 0 {
		seconds = 4
	}

	size := req.Size
	if size == "" {
		size = "720x1280"
	}

	ratios := map[string]float64{
		"seconds": float64(seconds),
		"size":    1,
	}
	if size == "1792x1024" || size == "1024x1792" {
		ratios["size"] = 1.666667
	}
	return ratios
}

func (a *TaskAdaptor) BuildRequestURL(info *relaycommon.RelayInfo) (string, error) {
	if a.videoStyle == "grsai" {
		return strings.TrimRight(a.baseURL, "/") + "/v1/api/generate", nil
	}
	if a.isGrokVideoAPI() {
		return strings.TrimRight(a.baseURL, "/") + "/v1/videos", nil
	}
	if info.Action == constant.TaskActionRemix {
		return fmt.Sprintf("%s/v1/videos/%s/remix", a.baseURL, info.OriginTaskID), nil
	}
	return fmt.Sprintf("%s/v1/videos", a.baseURL), nil
}

// BuildRequestHeader sets required headers.
func (a *TaskAdaptor) BuildRequestHeader(c *gin.Context, req *http.Request, info *relaycommon.RelayInfo) error {
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	if a.videoStyle == "flow-vnc" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "huasheng-video-platform/0.1")
		req.Header.Set("x-flow-video-backend", "vnc-copy-v1")
		req.Header.Set("idempotency-key", info.PublicTaskID)
		return nil
	}
	if a.isGrokVideoAPI() {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "OpenAI-Compatible-Client/1.0")
		return nil
	}
	req.Header.Set("Content-Type", c.Request.Header.Get("Content-Type"))
	return nil
}

func (a *TaskAdaptor) BuildRequestBody(c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, error) {
	if a.videoStyle == "flow-vnc" {
		var body map[string]any
		if err := common.UnmarshalBodyReusable(c, &body); err != nil {
			return nil, err
		}
		seconds, ok := body["duration"].(float64)
		if !ok || seconds < 3 || seconds > 15 || seconds != float64(int(seconds)) {
			return nil, fmt.Errorf("invalid Flow Omni duration")
		}
		if len(body) == 0 || body["mode"] != nil && body["mode"] != "text" {
			return nil, fmt.Errorf("Flow Omni reference mode is unavailable")
		}
		urls, err := flowReferences(body)
		if err != nil || body["model"] != info.UpstreamModelName {
			return nil, taskcommon.ErrReferencePreparation
		}
		body["model"] = info.UpstreamModelName
		body["seconds"] = int(seconds)
		body["mode"] = "text"
		body["reference_images"] = []string{}
		if len(urls) > 0 {
			client, err := service.GetHttpClientWithProxy(info.ChannelSetting.Proxy)
			if err != nil || client == nil {
				return nil, taskcommon.ErrReferencePreparation
			}
			ids, err := a.prepareFlowReferences(c.Request.Context(), client.Transport, urls)
			if err != nil {
				return nil, err
			}
			body["mode"] = "references"
			body["reference_images"] = ids
		}
		delete(body, "images")
		body["resolution"] = "1080p"
		delete(body, "duration")
		encoded, err := common.Marshal(body)
		return bytes.NewReader(encoded), err
	}
	if a.videoStyle == "grsai" {
		p := c.MustGet("grsai_video_request").(grsaiRequest)
		c.Set("grsai_video_has_reference", len(p.Videos) > 0 && (p.Model == "wan-3.0" || p.Model == "agnes-video-2.5"))
		b, err := common.Marshal(p)
		return bytes.NewReader(b), err
	}
	if a.isGrokVideoAPI() {
		return a.buildGrokVideoRequestBody(c, info)
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil, errors.Wrap(err, "get_request_body_failed")
	}
	cachedBody, err := storage.Bytes()
	if err != nil {
		return nil, errors.Wrap(err, "read_body_bytes_failed")
	}
	contentType := c.GetHeader("Content-Type")

	if strings.HasPrefix(contentType, "application/json") {
		var bodyMap map[string]interface{}
		if err := common.Unmarshal(cachedBody, &bodyMap); err == nil {
			bodyMap["model"] = info.UpstreamModelName
			if newBody, err := common.Marshal(bodyMap); err == nil {
				return bytes.NewReader(newBody), nil
			}
		}
		return bytes.NewReader(cachedBody), nil
	}

	if strings.Contains(contentType, "multipart/form-data") {
		formData, err := common.ParseMultipartFormReusable(c)
		if err != nil {
			return bytes.NewReader(cachedBody), nil
		}
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		writer.WriteField("model", info.UpstreamModelName)
		for key, values := range formData.Value {
			if key == "model" {
				continue
			}
			for _, v := range values {
				writer.WriteField(key, v)
			}
		}
		for fieldName, fileHeaders := range formData.File {
			for _, fh := range fileHeaders {
				f, err := fh.Open()
				if err != nil {
					continue
				}
				ct := fh.Header.Get("Content-Type")
				if ct == "" || ct == "application/octet-stream" {
					buf512 := make([]byte, 512)
					n, _ := io.ReadFull(f, buf512)
					ct = http.DetectContentType(buf512[:n])
					// Re-open after sniffing so the full content is copied below
					f.Close()
					f, err = fh.Open()
					if err != nil {
						continue
					}
				}
				h := make(textproto.MIMEHeader)
				h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, fh.Filename))
				h.Set("Content-Type", ct)
				part, err := writer.CreatePart(h)
				if err != nil {
					f.Close()
					continue
				}
				io.Copy(part, f)
				f.Close()
			}
		}
		writer.Close()
		c.Request.Header.Set("Content-Type", writer.FormDataContentType())
		return &buf, nil
	}

	return common.ReaderOnly(storage), nil
}

// DoRequest delegates to common helper.
func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	if a.videoStyle == "grsai" || a.videoStyle == "flow-vnc" {
		c.Set("grsai_video_submitted", true)
	}
	resp, err := channel.DoTaskApiRequest(a, c, info, requestBody)
	if err == nil && resp != nil && a.videoStyle == "flow-vnc" && resp.StatusCode == http.StatusAccepted {
		// Flow creates an asynchronous task with 202. The shared task relay only
		// accepts 200 before parsing and storing the upstream task ID.
		resp.StatusCode = http.StatusOK
		resp.Status = "200 OK"
	}
	return resp, err
}

// DoResponse handles upstream response, returns taskID etc.
func (a *TaskAdaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (taskID string, taskData []byte, taskErr *dto.TaskError) {
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		taskErr = service.TaskErrorWrapper(err, "read_response_body_failed", http.StatusInternalServerError)
		return
	}
	_ = resp.Body.Close()
	if a.videoStyle == "grsai" {
		return a.grsaiAccepted(c, responseBody, info)
	}
	if a.isGrokVideoAPI() {
		return a.doGrokVideoResponse(c, responseBody, info)
	}

	// Parse Sora response
	var dResp responseTask
	if err := common.Unmarshal(responseBody, &dResp); err != nil {
		taskErr = service.TaskErrorWrapper(errors.Wrapf(err, "body: %s", responseBody), "unmarshal_response_body_failed", http.StatusInternalServerError)
		return
	}

	upstreamID := dResp.ID
	if upstreamID == "" {
		upstreamID = dResp.TaskID
	}
	if upstreamID == "" {
		taskErr = service.TaskErrorWrapper(fmt.Errorf("task_id is empty"), "invalid_response", http.StatusInternalServerError)
		return
	}
	if a.videoStyle == "flow-vnc" && (!grsaiID.MatchString(upstreamID) || (dResp.ID != "" && dResp.TaskID != "" && dResp.ID != dResp.TaskID)) {
		taskErr = service.TaskErrorWrapper(fmt.Errorf("invalid Flow Omni task id"), "invalid_response", http.StatusBadGateway)
		return
	}

	// 使用公开 task_xxxx ID 返回给客户端
	dResp.ID = info.PublicTaskID
	dResp.TaskID = info.PublicTaskID
	c.JSON(http.StatusOK, dResp)
	return upstreamID, responseBody, nil
}

// FetchTask fetch task status
func (a *TaskAdaptor) FetchTask(baseUrl, key string, body map[string]any, proxy string) (*http.Response, error) {
	taskID, ok := body["task_id"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid task_id")
	}
	if a.videoStyle == "flow-vnc" && !grsaiID.MatchString(taskID) {
		return nil, fmt.Errorf("invalid Flow Omni task id")
	}

	if a.videoStyle == "grsai" {
		ref, _ := body["video_reference"].(bool)
		return a.fetchGrsai(baseUrl, key, taskID, proxy, ref)
	}
	uri := fmt.Sprintf("%s/v1/videos/%s", strings.TrimRight(baseUrl, "/"), taskID)

	req, err := http.NewRequest(http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "Bearer "+key)
	if a.videoStyle == "flow-vnc" {
		req.Header.Set("User-Agent", "huasheng-video-platform/0.1")
	}

	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, fmt.Errorf("new proxy http client failed: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil || a.videoStyle != "flow-vnc" || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return nil, fmt.Errorf("invalid Flow task receipt")
	}
	var receipt responseTask
	if json.Unmarshal(data, &receipt) != nil || receipt.ID != taskID {
		return nil, fmt.Errorf("Flow task receipt ID mismatch")
	}
	switch receipt.Status {
	case "succeeded":
		if err := service.StoreFlowVideo(context.Background(), taskID, baseUrl, key, proxy); err != nil {
			return nil, err
		}
		receipt.Status = "completed"
		receipt.Progress = 100
	case "queued", "pending", "running", "processing", "in_progress":
		receipt.Status = "in_progress"
	case "failed", "cancelled":
	default:
		return nil, fmt.Errorf("unknown Flow task status")
	}
	// The public task serves content from R2; never persist a provider URL.
	receipt.VideoURL = ""
	receipt.RemixedFromVideoID = ""
	data, err = json.Marshal(receipt)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data)), Header: make(http.Header), ContentLength: int64(len(data))}, nil
}

func (a *TaskAdaptor) GetModelList() []string {
	return ModelList
}

func (a *TaskAdaptor) GetChannelName() string {
	return ChannelName
}

func (a *TaskAdaptor) ParseTaskResult(respBody []byte) (*relaycommon.TaskInfo, error) {
	if a.isGrokVideoAPI() {
		return parseGrokVideoTaskResult(respBody)
	}
	resTask := responseTask{}
	if err := common.Unmarshal(respBody, &resTask); err != nil {
		return nil, errors.Wrap(err, "unmarshal task result failed")
	}

	taskResult := relaycommon.TaskInfo{
		Code: 0,
	}

	switch resTask.Status {
	case "queued", "pending":
		taskResult.Status = model.TaskStatusQueued
	case "processing", "in_progress":
		taskResult.Status = model.TaskStatusInProgress
	case "completed":
		taskResult.Status = model.TaskStatusSuccess
		// Url intentionally left empty — the caller constructs the proxy URL using the public task ID
	case "failed", "cancelled":
		taskResult.Status = model.TaskStatusFailure
		if resTask.Error != nil {
			taskResult.Reason = resTask.Error.Message
		} else {
			taskResult.Reason = "task failed"
		}
	default:
	}
	if resTask.Progress > 0 && resTask.Progress < 100 {
		taskResult.Progress = fmt.Sprintf("%d%%", resTask.Progress)
	}

	return &taskResult, nil
}

func (a *TaskAdaptor) ConvertToOpenAIVideo(task *model.Task) ([]byte, error) {
	// A local failure or timeout can retain an older queued receipt. Do not
	// expose stale state, provider identifiers or raw failure text to Studio.
	if task.Group == "studio-video-official" && task.Status == model.TaskStatusFailure {
		return common.Marshal(dto.OpenAIVideo{ID: task.TaskID, TaskID: task.TaskID, Object: "video", Model: task.Properties.OriginModelName,
			Status: dto.VideoStatusFailed, Progress: 100, CreatedAt: task.CreatedAt, CompletedAt: task.FinishTime})
	}
	var g grsaiVideoStatus
	if common.Unmarshal(task.Data, &g) == nil && g.Grsai {
		d := g.responseTask
		d.ID = task.TaskID
		d.TaskID = task.TaskID
		d.Object = "video"
		d.Model = task.Properties.OriginModelName
		d.Status = task.Status.ToVideoStatus()
		if task.Status == model.TaskStatusNotStart {
			d.Status = dto.VideoStatusQueued
		}
		d.CreatedAt = task.CreatedAt
		if task.Status == model.TaskStatusSuccess {
			d.VideoURL = taskcommon.BuildProxyURL(task.TaskID)
			d.CompletedAt = task.FinishTime
		}
		return common.Marshal(d)
	}
	if data, ok, err := convertGrokTaskToOpenAIVideo(task); ok || err != nil {
		return data, err
	}
	data := task.Data
	var err error
	if data, err = sjson.SetBytes(data, "id", task.TaskID); err != nil {
		return nil, errors.Wrap(err, "set id failed")
	}
	return data, nil
}
