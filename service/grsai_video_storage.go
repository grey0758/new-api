package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// The site provisions bucket-scoped, short-lived credentials in a private file.
// Re-read the file for each operation so rotation needs no application restart.
type videoR2Credentials struct {
	Account         string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

var cfAccountID = regexp.MustCompile("^[a-f0-9]{32}$")
var videoR2Client = &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

const maxGrsaiVideoBytes int64 = 1 << 30

func videoR2Request(ctx context.Context, method, id string, body io.Reader, length int64, headers http.Header) (*http.Response, error) {
	path := os.Getenv("GRSAI_VIDEO_R2_CREDENTIALS_FILE")
	if path == "" {
		path = "/data/grsai-private/r2.json"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read video R2 credentials: %w", err)
	}
	var c videoR2Credentials
	if json.Unmarshal(data, &c) != nil || !cfAccountID.MatchString(c.Account) || c.Bucket != "videosgp-3016-video-cache" || c.AccessKeyID == "" || c.SecretAccessKey == "" || c.SessionToken == "" {
		return nil, fmt.Errorf("invalid video R2 configuration")
	}
	key := sha256.Sum256([]byte(id))
	endpoint := fmt.Sprintf("https://%s.r2.cloudflarestorage.com/%s/videos/%x.mp4", c.Account, c.Bucket, key)
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	for k, vs := range headers {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.ContentLength = length
	payloadHash := req.Header.Get("X-Amz-Content-Sha256")
	if payloadHash == "" {
		payloadHash = fmt.Sprintf("%x", sha256.Sum256(nil))
		req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	}
	creds := aws.Credentials{AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey, SessionToken: c.SessionToken}
	if err = v4.NewSigner().SignHTTP(ctx, creds, req, payloadHash, "s3", "auto", time.Now()); err != nil {
		return nil, err
	}
	return videoR2Client.Do(req)
}

// Copy only the provider's media after a matching terminal receipt. Storage
// failures leave the task pending for another poll of the same upstream ID.
func StoreGrsaiVideo(ctx context.Context, id, source string) error {
	exists, err := videoR2ObjectExists(ctx, id)
	if err != nil || exists {
		return err
	}
	u, err := url.Parse(source)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !(strings.HasSuffix(u.Hostname(), ".aitohumanize.com") || strings.HasSuffix(u.Hostname(), ".grsai.com") || strings.HasSuffix(u.Hostname(), ".grsaiapi.com")) {
		return fmt.Errorf("unrecognized GRSAI media origin")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	resp, err := videoR2Client.Do(req)
	if err != nil {
		return fmt.Errorf("GRSAI media download failed")
	}
	defer resp.Body.Close()
	return storeVerifiedVideoResponse(ctx, id, resp)
}

func StoreFlowVideo(ctx context.Context, id, base, key, proxy string) error {
	exists, err := videoR2ObjectExists(ctx, id)
	if err != nil || exists {
		return err
	}
	root, err := url.Parse(base)
	if err != nil || root.Scheme != "https" || root.User != nil || root.Port() != "" || root.Hostname() != "flowapitmp.opencodex.uk" || (root.Path != "" && root.Path != "/" && root.Path != "/v1") || root.RawQuery != "" || root.Fragment != "" || key == "" {
		return fmt.Errorf("unrecognized Flow media origin")
	}
	u, err := url.Parse("https://flowapitmp.opencodex.uk/v1/videos/" + url.PathEscape(id) + "/content")
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", "huasheng-video-platform/0.1")
	client, err := GetHttpClientWithProxy(proxy)
	if err != nil || client == nil {
		return fmt.Errorf("Flow media client unavailable")
	}
	boundedClient := *client
	boundedClient.Timeout = 5 * time.Minute
	boundedClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := boundedClient.Do(req)
	if err != nil {
		return fmt.Errorf("Flow media download failed")
	}
	defer resp.Body.Close()
	return storeVerifiedVideoResponse(ctx, id, resp)
}

func videoR2ObjectExists(ctx context.Context, id string) (bool, error) {
	head, err := videoR2Request(ctx, http.MethodHead, id, nil, 0, nil)
	if err != nil {
		return false, err
	}
	head.Body.Close()
	if head.StatusCode == 200 {
		return true, nil
	}
	if head.StatusCode != 404 {
		return false, fmt.Errorf("video R2 lookup returned %d", head.StatusCode)
	}
	return false, nil
}

func storeVerifiedVideoResponse(ctx context.Context, id string, resp *http.Response) error {
	if resp.StatusCode != 200 || resp.ContentLength > maxGrsaiVideoBytes {
		return fmt.Errorf("invalid video media response %d", resp.StatusCode)
	}
	reader := bufio.NewReader(resp.Body)
	start, err := reader.Peek(12)
	if err != nil || !bytes.Equal(start[4:8], []byte("ftyp")) {
		return fmt.Errorf("video result is not an MP4")
	}
	file, err := os.CreateTemp("", "grsai-video-*.mp4")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	digest := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, digest), io.LimitReader(reader, maxGrsaiVideoBytes+1))
	if err != nil || size > maxGrsaiVideoBytes || resp.ContentLength >= 0 && size != resp.ContentLength {
		return fmt.Errorf("incomplete or oversized GRSAI video")
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	headers := make(http.Header)
	headers.Set("Content-Type", "video/mp4")
	headers.Set("Cache-Control", "private, max-age=86400")
	headers.Set("If-None-Match", "*")
	headers.Set("X-Amz-Meta-Expires", strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10))
	headers.Set("X-Amz-Content-Sha256", hex.EncodeToString(digest.Sum(nil)))
	saved, err := videoR2Request(ctx, http.MethodPut, id, file, size, headers)
	if err != nil {
		return err
	}
	defer saved.Body.Close()
	if saved.StatusCode != http.StatusOK && saved.StatusCode != http.StatusPreconditionFailed {
		return fmt.Errorf("video R2 upload returned %d", saved.StatusCode)
	}
	return nil
}

func ReadGrsaiVideo(ctx context.Context, id, byteRange string) (*http.Response, error) {
	headers := make(http.Header)
	if byteRange != "" {
		headers.Set("Range", byteRange)
	}
	resp, err := videoR2Request(ctx, http.MethodGet, id, nil, 0, headers)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 && resp.StatusCode != 206 {
		return resp, nil
	}
	expires, err := strconv.ParseInt(resp.Header.Get("X-Amz-Meta-Expires"), 10, 64)
	remaining := expires - time.Now().Unix()
	if err != nil || remaining <= 0 || remaining > 86400 {
		resp.Body.Close()
		resp.StatusCode = 410
		resp.Body = http.NoBody
		resp.ContentLength = 0
		return resp, nil
	}
	resp.Header.Set("Cache-Control", fmt.Sprintf("private, max-age=%d", remaining))
	return resp, nil
}
