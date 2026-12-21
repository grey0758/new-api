package sora

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	_ "golang.org/x/image/webp"
)

const flowOrigin = "https://flowapitmp.opencodex.uk"
const maxStudioReferenceBytes = 5 << 20

var studioReferenceURL = regexp.MustCompile(`^https://(studio1?\.open-codex\.com|pixgenhub\.com|pixgenpro\.com)/api/public-reference/[A-Za-z0-9_-]{1,128}\?variant=(original|padded)&expires=([0-9]{13})&signature=[0-9a-f]{64}$`)
var flowReferenceID = regexp.MustCompile(`^ref_[0-9a-f]{32}$`)

func flowReferences(body map[string]any) ([]string, error) {
	prompt, ok := body["prompt"].(string)
	if !ok || utf8.RuneCountInString(prompt) > 5000 {
		return nil, fmt.Errorf("invalid Flow prompt (max 5000 characters)")
	}
	value, present := body["images"]
	if !present {
		return nil, nil
	}
	values, ok := value.([]any)
	if body["model"] != "omni-1.2-flash" || !ok || len(values) < 1 || len(values) > 3 {
		return nil, fmt.Errorf("Omni 1.2 Flash requires one to three Studio references in image mode")
	}
	urls := make([]string, len(values))
	now := time.Now().UnixMilli()
	for i, val := range values {
		raw, _ := val.(string)
		m := studioReferenceURL.FindStringSubmatch(raw)
		if m == nil {
			return nil, fmt.Errorf("expected a signed Studio reference")
		}
		expires, err := strconv.ParseInt(m[3], 10, 64)
		if err != nil || expires <= now || expires-now > (24*time.Hour+time.Minute).Milliseconds() {
			return nil, fmt.Errorf("invalid Studio reference expiry")
		}
		urls[i] = raw
	}
	return urls, nil
}

// Keep the configured transport, but never carry cookies, provider headers or
// redirects between Studio (signed media GET) and Flow (authenticated upload).
func (a *TaskAdaptor) prepareFlowReferences(ctx context.Context, transport http.RoundTripper, urls []string) ([]string, error) {
	if strings.TrimSuffix(a.baseURL, "/") != flowOrigin || a.apiKey == "" {
		return nil, taskcommon.ErrReferencePreparation
	}
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ids := make([]string, 0, len(urls))
	for _, raw := range urls {
		id, err := a.uploadFlowReference(ctx, client, raw)
		if err != nil {
			// In particular, do not let url.Error include the signed source URL.
			return nil, taskcommon.ErrReferencePreparation
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (a *TaskAdaptor) uploadFlowReference(ctx context.Context, client *http.Client, raw string) (string, error) {
	get, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return "", err
	}
	src, err := client.Do(get)
	if err != nil {
		return "", err
	}
	defer src.Body.Close()
	if src.StatusCode != http.StatusOK || src.ContentLength > maxStudioReferenceBytes {
		return "", taskcommon.ErrReferencePreparation
	}
	data, err := io.ReadAll(io.LimitReader(src.Body, maxStudioReferenceBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxStudioReferenceBytes {
		return "", taskcommon.ErrReferencePreparation
	}
	typ, _, err := mime.ParseMediaType(src.Header.Get("Content-Type"))
	cfg, format, decodeErr := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || decodeErr != nil || typ != "image/"+format ||
		(format != "png" && format != "jpeg" && format != "webp") ||
		min(cfg.Width, cfg.Height) < 16 || max(cfg.Width, cfg.Height) > 8192 || cfg.Width*cfg.Height > 32000000 {
		return "", taskcommon.ErrReferencePreparation
	}

	// Flow fully decodes the raw file (including frame-count validation).
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, flowOrigin+"/v1/videos/references", bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	post.Header.Set("Authorization", "Bearer "+a.apiKey)
	post.Header.Set("Content-Type", typ)
	post.Header.Set("User-Agent", "huasheng-video-platform/0.1")
	resp, err := client.Do(post)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var receipt struct {
		ID     string `json:"id"`
		Object string `json:"object"`
		Mime   string `json:"mime_type"`
		Bytes  int    `json:"bytes"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
		Hash   string `json:"sha256"`
	}
	reply, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	if err != nil || resp.StatusCode != http.StatusCreated || len(reply) > 4096 || common.Unmarshal(reply, &receipt) != nil ||
		receipt.Object != "video.reference" || !flowReferenceID.MatchString(receipt.ID) ||
		receipt.Mime != typ || receipt.Width != cfg.Width || receipt.Height != cfg.Height ||
		receipt.Bytes != len(data) || receipt.Hash != fmt.Sprintf("%x", sha256.Sum256(data)) {
		return "", taskcommon.ErrReferencePreparation
	}
	return receipt.ID, nil
}
