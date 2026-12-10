package sora

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type grsaiSpec struct {
	minSeconds, maxSeconds int
	base                   string
	rates                  map[string]int
}

var grsaiModels = map[string]grsaiSpec{
	"wan-3.0":         {2, 30, "480p", map[string]int{"480p": 2700, "720p": 5400, "1080p": 10800}},
	"happywan":        {2, 45, "480p", map[string]int{"480p": 5100, "720p": 10200, "1080p": 20400}},
	"minimax-h3":      {1, 15, "480p", map[string]int{"480p": 1000, "768p": 1400, "1080p": 3000}},
	"agnes-video-2.5": {4, 12, "720p", map[string]int{"720p": 2000, "1080p": 3400, "2k": 4600}},
}
var grsaiID = regexp.MustCompile("^[A-Za-z0-9_-]{1,180}$")

type grsaiRequest struct {
	Model       string   `json:"model"`
	Prompt      string   `json:"prompt"`
	Duration    int      `json:"duration"`
	Resolution  string   `json:"resolution"`
	AspectRatio string   `json:"aspectRatio"`
	Images      []string `json:"images,omitempty"`
	Audios      []string `json:"audios,omitempty"`
	Videos      []struct {
		URL          string          `json:"url"`
		StartSeconds *int            `json:"startSeconds,omitempty"`
		RequireAudio json.RawMessage `json:"requireAudio,omitempty"`
	} `json:"videos,omitempty"`
	FirstFrame  string `json:"firstFrame,omitempty"`
	LastFrame   string `json:"lastFrame,omitempty"`
	Seed        *int   `json:"seed,omitempty"`
	PromptSkill *bool  `json:"promptSkill,omitempty"`
	ReplyType   string `json:"replyType"`
}

func grsaiRequestFromContext(c *gin.Context) (grsaiRequest, error) {
	var p grsaiRequest
	r, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return p, err
	}
	if !strings.HasPrefix(c.ContentType(), "application/json") {
		return p, fmt.Errorf("GRSAI videos require JSON")
	}
	// Decode provider-native optional fields and OpenAI aliases from the reusable body.
	var fields map[string]json.RawMessage
	if err = common.UnmarshalBodyReusable(c, &fields); err != nil {
		return p, err
	}
	for _, k := range []string{"model", "prompt", "duration", "resolution", "images", "replyType"} {
		delete(fields, k)
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(body, &p); err != nil {
		return p, err
	}
	p.Model = r.Model
	p.Prompt = r.Prompt
	p.Duration = r.Duration
	p.Images = r.Images
	p.ReplyType = "async"
	if p.AspectRatio != "" && r.AspectRatio != "" && p.AspectRatio != r.AspectRatio {
		return p, fmt.Errorf("aspect_ratio and aspectRatio differ")
	}
	if p.AspectRatio == "" {
		p.AspectRatio = r.AspectRatio
	}
	spec, ok := grsaiModels[p.Model]
	if !ok {
		return p, fmt.Errorf("unsupported GRSAI video model")
	}
	if r.Seconds != "" {
		v, e := strconv.Atoi(r.Seconds)
		if e != nil || (p.Duration != 0 && p.Duration != v) {
			return p, fmt.Errorf("seconds and duration must match")
		}
		p.Duration = v
	}
	p.Resolution = strings.ToLower(r.Resolution)
	if r.Size != "" {
		if spec.rates[strings.ToLower(r.Size)] == 0 {
			return p, fmt.Errorf("size must specify a supported resolution tier")
		}
		if p.Resolution != "" && p.Resolution != strings.ToLower(r.Size) {
			return p, fmt.Errorf("size and resolution differ")
		}
		p.Resolution = strings.ToLower(r.Size)
	}
	if p.Resolution == "" {
		p.Resolution = spec.base
	}
	if spec.rates[p.Resolution] == 0 || p.Duration < spec.minSeconds || p.Duration > spec.maxSeconds || (p.Model == "minimax-h3" && p.Resolution == "1080p" && p.Duration > 10) {
		return p, fmt.Errorf("unsupported resolution or duration for %s", p.Model)
	}
	if p.AspectRatio == "" {
		p.AspectRatio = "16:9"
	}
	if p.Model == "minimax-h3" {
		switch p.AspectRatio {
		case "16:9", "landscape":
			p.AspectRatio = "landscape"
		case "9:16", "portrait":
			p.AspectRatio = "portrait"
		default:
			return p, fmt.Errorf("invalid minimax aspect ratio")
		}
		if len(p.Videos) > 0 || (p.FirstFrame == "") != (p.LastFrame == "") {
			return p, fmt.Errorf("minimax supports paired frames, images or audio")
		}
	} else {
		switch p.AspectRatio {
		case "16:9", "9:16", "21:9", "4:3", "1:1", "3:4":
		default:
			return p, fmt.Errorf("unsupported aspect ratio")
		}
	}
	if (p.FirstFrame != "" || p.LastFrame != "") && (len(p.Images) > 0 || len(p.Audios) > 0) {
		return p, fmt.Errorf("frame inputs conflict with images or audio")
	}
	return p, nil
}

type grsaiReceipt struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Progress int    `json:"progress"`
	Error    string `json:"error"`
	Results  []struct {
		URL string `json:"url"`
	} `json:"results"`
	Usage struct {
		InputSeconds *float64 `json:"input_video_duration"`
	} `json:"usage"`
}

// The poller persists this normalized receipt without supplier URLs or credentials.
type grsaiVideoStatus struct {
	responseTask
	Grsai        bool    `json:"grsai_video"`
	InputSeconds float64 `json:"grsai_input_seconds,omitempty"`
}

func (a *TaskAdaptor) validateGrsai(c *gin.Context) *dto.TaskError {
	p, err := grsaiRequestFromContext(c)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	c.Set("grsai_video_request", p)
	return nil
}
func (a *TaskAdaptor) grsaiAccepted(c *gin.Context, raw []byte, info *relaycommon.RelayInfo) (string, []byte, *dto.TaskError) {
	var r grsaiReceipt
	if json.Unmarshal(raw, &r) != nil || !grsaiID.MatchString(r.ID) || (r.Status != "running" && r.Status != "queued" && r.Status != "succeeded") {
		return "", nil, service.TaskErrorWrapperLocal(fmt.Errorf("GRSAI did not return an accepted task ID"), "invalid_grsai_receipt", 502)
	}
	public := responseTask{ID: info.PublicTaskID, TaskID: info.PublicTaskID, Object: "video", Model: info.OriginModelName, Status: "queued"}
	stored, _ := json.Marshal(grsaiVideoStatus{responseTask: public, Grsai: true})
	c.JSON(200, public)
	return r.ID, stored, nil
}

func (a *TaskAdaptor) fetchGrsai(base, key, id, proxy string, withReference bool) (*http.Response, error) {
	if !grsaiID.MatchString(id) {
		return nil, fmt.Errorf("invalid GRSAI task ID")
	}
	req, err := http.NewRequest("GET", strings.TrimRight(base, "/")+"/v1/api/result?id="+url.QueryEscape(id), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r grsaiReceipt
	if resp.StatusCode != 200 && resp.StatusCode != 400 {
		return nil, fmt.Errorf("GRSAI poll HTTP %d", resp.StatusCode)
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil || r.ID != id {
		return nil, fmt.Errorf("GRSAI poll receipt ID mismatch")
	}
	v := grsaiVideoStatus{Grsai: true}
	switch r.Status {
	case "queued", "running":
		v.Status = "in_progress"
		if r.Progress > 0 && r.Progress < 100 {
			v.Progress = r.Progress
		}
	case "failed", "violation":
		v.Status = "failed"
		v.Error = &struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		}{r.Error, "video_generation_failed"}
	case "succeeded":
		if resp.StatusCode != 200 || len(r.Results) != 1 || r.Results[0].URL == "" {
			return nil, fmt.Errorf("incomplete GRSAI success receipt")
		}
		if withReference && (r.Usage.InputSeconds == nil || *r.Usage.InputSeconds < 0) {
			return nil, fmt.Errorf("missing GRSAI reference duration")
		}
		if r.Usage.InputSeconds != nil {
			v.InputSeconds = *r.Usage.InputSeconds
		}
		if err = service.StoreGrsaiVideo(context.Background(), id, r.Results[0].URL); err != nil {
			return nil, err
		}
		v.Status = "completed"
		v.Progress = 100
	default:
		return nil, fmt.Errorf("unknown GRSAI poll status")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header)}, nil
}

func (a *TaskAdaptor) AdjustBillingOnComplete(task *model.Task, result *relaycommon.TaskInfo) int {
	if a.videoStyle != "grsai" {
		return 0
	}
	bc := task.PrivateData.BillingContext
	if bc == nil || !bc.HasVideoReference {
		return 0
	}
	var status grsaiVideoStatus
	if json.Unmarshal(task.Data, &status) != nil || !status.Grsai || status.InputSeconds <= 0 {
		return 0
	}
	return task.Quota + int(math.Round(bc.ModelPrice*bc.GroupRatio*bc.OtherRatios["resolution"]*status.InputSeconds*common.QuotaPerUnit))
}
