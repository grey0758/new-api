package sora

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	_ "golang.org/x/image/webp"
)

const flowOrigin = "https://flowapitmp.opencodex.uk"

// Match the receiver's byte limit. Keep its dimension and pixel limits too.
const maxStudioReferenceBytes = 8 << 20
const flowReferenceBudget = 75 * time.Second
const flowReferenceUploadTimeout = 40 * time.Second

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
	ctx, cancel := context.WithTimeout(ctx, flowReferenceBudget)
	defer cancel()
	readClient := &http.Client{Transport: transport, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	writeClient := *readClient
	writeClient.Timeout = flowReferenceUploadTimeout
	ids := make([]string, 0, len(urls))
	for i, raw := range urls {
		var ref flowReference
		err := referenceStep(ctx, "source", i, len(urls), func() *referenceFault {
			var fault *referenceFault
			ref, fault = readReference(ctx, readClient, raw)
			return fault
		})
		if err != nil {
			return nil, err
		}
		var id string
		err = referenceStep(ctx, "upload", i, len(urls), func() *referenceFault {
			var fault *referenceFault
			id, fault = a.postReference(ctx, &writeClient, ref)
			return fault
		})
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

type flowReference struct {
	data          []byte
	typ           string
	width, height int
}

type referenceFault struct {
	reason    string
	status    int
	transient bool
}

func referenceNetworkFault(err error) *referenceFault {
	var n net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &n) && n.Timeout()) {
		return &referenceFault{reason: "timeout", transient: true}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		return &referenceFault{reason: "interrupted", transient: true}
	}
	return &referenceFault{reason: "transport"}
}

func referenceStatusFault(status int) *referenceFault {
	return &referenceFault{reason: "http", status: status, transient: status == 502 || status == 503 || status == 504}
}

// The only POST here stores an unbilled local reference. Reuse the original
// bytes on retry. Never repeat generation or restart previously stored slots.
func referenceStep(ctx context.Context, stage string, slot, count int, action func() *referenceFault) error {
	for attempt := 1; attempt <= 2; attempt++ {
		if ctx.Err() != nil {
			break
		}
		start := time.Now()
		fault := action()
		if fault == nil {
			return nil
		}
		retry := attempt == 1 && fault.transient && ctx.Err() == nil
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 2*time.Second {
			retry = false
		}
		// No source URLs, user content, provider errors or authentication headers.
		common.SysError(fmt.Sprintf("omni_reference stage=%s slot=%d/%d attempt=%d reason=%s status=%d elapsed_ms=%d retry=%t", stage, slot+1, count, attempt, fault.reason, fault.status, time.Since(start).Milliseconds(), retry))
		if !retry {
			break
		}
		select {
		case <-ctx.Done():
			return taskcommon.ErrReferencePreparation
		case <-time.After(250 * time.Millisecond):
		}
	}
	return taskcommon.ErrReferencePreparation
}

func readReference(ctx context.Context, client *http.Client, raw string) (flowReference, *referenceFault) {
	var empty flowReference
	get, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return empty, &referenceFault{reason: "request"}
	}
	src, err := client.Do(get)
	if err != nil {
		return empty, referenceNetworkFault(err)
	}
	defer src.Body.Close()
	if src.StatusCode != http.StatusOK {
		return empty, referenceStatusFault(src.StatusCode)
	}
	if src.ContentLength > maxStudioReferenceBytes {
		return empty, &referenceFault{reason: "size"}
	}
	data, err := io.ReadAll(io.LimitReader(src.Body, maxStudioReferenceBytes+1))
	if err != nil {
		return empty, referenceNetworkFault(err)
	}
	if len(data) == 0 || len(data) > maxStudioReferenceBytes {
		return empty, &referenceFault{reason: "size"}
	}
	if src.ContentLength > 0 && int64(len(data)) != src.ContentLength {
		return empty, &referenceFault{reason: "truncated", transient: true}
	}
	typ, _, err := mime.ParseMediaType(src.Header.Get("Content-Type"))
	if err != nil {
		return empty, &referenceFault{reason: "mime"}
	}
	switch typ {
	case "image/png", "image/jpeg", "image/jpg", "image/webp", "application/octet-stream":
	default:
		return empty, &referenceFault{reason: "mime"}
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg" && format != "webp") || http.DetectContentType(data) != "image/"+format {
		return empty, &referenceFault{reason: "format"}
	}
	if min(cfg.Width, cfg.Height) < 16 || max(cfg.Width, cfg.Height) > 8192 || cfg.Width*cfg.Height > 32000000 {
		return empty, &referenceFault{reason: "dimensions"}
	}
	// A Studio upload can carry the browser's original label. Trust the
	// signature and decoder only when they agree. Flow fully decodes and
	// verifies the frame count before it issues a receipt for the same bytes.
	return flowReference{data: data, typ: "image/" + format, width: cfg.Width, height: cfg.Height}, nil
}

func (a *TaskAdaptor) postReference(ctx context.Context, client *http.Client, ref flowReference) (string, *referenceFault) {
	data, typ := ref.data, ref.typ
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, flowOrigin+"/v1/videos/references", bytes.NewReader(data))
	if err != nil {
		return "", &referenceFault{reason: "request"}
	}
	post.Header.Set("Authorization", "Bearer "+a.apiKey)
	post.Header.Set("Content-Type", typ)
	post.Header.Set("User-Agent", "huasheng-video-platform/0.1")
	resp, err := client.Do(post)
	if err != nil {
		return "", referenceNetworkFault(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return "", referenceStatusFault(resp.StatusCode)
	}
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
	if err != nil || len(reply) > 4096 || common.Unmarshal(reply, &receipt) != nil ||
		receipt.Object != "video.reference" || !flowReferenceID.MatchString(receipt.ID) ||
		receipt.Mime != typ || receipt.Width != ref.width || receipt.Height != ref.height ||
		receipt.Bytes != len(data) || receipt.Hash != fmt.Sprintf("%x", sha256.Sum256(data)) {
		return "", &referenceFault{reason: "receipt"}
	}
	return receipt.ID, nil
}
