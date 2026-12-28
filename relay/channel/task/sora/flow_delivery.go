package sora

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/service"
)

const flowDeliveryLimit = 30 * time.Minute

func omniModel(name string) bool {
	return name == "omni-1.2-flash" || name == "omni-1.1-flash"
}

// Failure here describes delivery, never proof that a paid upstream job did
// not execute. Do not retry submission or forward provider diagnostics.
func flowFailure(id, name, code string, submitted int64) (*http.Response, error) {
	message := "Omni video delivery failed. Do not resubmit automatically."
	switch code {
	case "flow_result_unconfirmed":
		message = "Omni video result could not be confirmed. Do not resubmit automatically."
	case "flow_generation_timeout":
		message = "Omni video generation timed out without a confirmed result. Do not resubmit automatically."
	case "flow_delivery_timeout":
		message = "Omni video was not delivered within 30 minutes. Do not resubmit automatically."
	}
	return flowResponse(dto.OpenAIVideo{ID: id, Object: "video", Model: name, CreatedAt: submitted, CompletedAt: time.Now().Unix(),
		Status: dto.VideoStatusFailed, Progress: 100, Error: &dto.OpenAIVideoError{Code: code, Message: message}})
}

func flowResponse(v any) (*http.Response, error) {
	b, err := common.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header), ContentLength: int64(len(b))}, nil
}

// Use the local submission clock. Try one final read before expiring an
// undelivered job, so a saved result wins over an old progress snapshot.
func fetchFlow(client *http.Client, req *http.Request, id, name string, submitted int64, base, key, proxy string) (*http.Response, error) {
	r, err := readFlow(client, req, id, name, base, key, proxy)
	if err == nil {
		switch r.Status {
		case "succeeded":
			r.Status = "completed"
			r.Progress = 100
			return flowResponse(r)
		case "unknown":
			// Flow persists unknown as terminal after dispatch. Other providers
			// use the same word for pending acknowledgments.
			code := "flow_result_unconfirmed"
			if r.Error.Code == "video_browser_base_wait_timeout" || r.Error.Code == "TimeoutError" || r.Error.Code == "video_browser_wait_timeout_no_resubmit" {
				code = "flow_generation_timeout"
			}
			return flowFailure(id, r.Model, code, r.CreatedAt)
		case "failed", "cancelled":
			if r.Error == nil || r.Error.Message == "" {
				return flowFailure(id, r.Model, "flow_delivery_failed", r.CreatedAt)
			}
			return flowResponse(r)
		}
	}
	if omniModel(name) && submitted > 0 && time.Since(time.Unix(submitted, 0)) >= flowDeliveryLimit {
		return flowFailure(id, name, "flow_delivery_timeout", submitted)
	}
	if err != nil {
		return nil, err
	}
	return flowResponse(r)
}

func readFlow(client *http.Client, req *http.Request, id, name, base, key, proxy string) (responseTask, error) {
	var r responseTask
	bounded := *client
	if bounded.Timeout <= 0 || bounded.Timeout > 20*time.Second {
		bounded.Timeout = 20 * time.Second
	}
	bounded.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := bounded.Do(req)
	if err != nil {
		return r, fmt.Errorf("Flow task status unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return r, fmt.Errorf("Flow task status HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(b) > 1<<20 || common.Unmarshal(b, &r) != nil {
		return r, fmt.Errorf("invalid Flow task receipt")
	}
	if r.ID != id || (r.TaskID != "" && r.TaskID != id) || (name != "" && r.Model != "" && r.Model != name) {
		return r, fmt.Errorf("Flow task receipt mismatch")
	}
	r.TaskID = ""
	r.VideoURL = ""
	r.RemixedFromVideoID = ""
	switch r.Status {
	case "succeeded":
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := service.StoreFlowVideo(ctx, id, base, key, proxy); err != nil {
			return r, err
		}
	case "queued", "pending", "running", "processing", "in_progress":
		r.Status = "in_progress"
	case "failed", "cancelled":
		r.Progress = 100
	case "unknown":
		if r.Object != "video" || !omniModel(r.Model) || r.Error == nil || r.Error.Code == "" {
			return r, fmt.Errorf("incomplete Flow terminal receipt")
		}
	default:
		return r, fmt.Errorf("unknown Flow task status")
	}
	return r, nil
}
