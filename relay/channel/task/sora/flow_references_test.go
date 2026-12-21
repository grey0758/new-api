package sora

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type flowReferenceTransport func(*http.Request) (*http.Response, error)

func (f flowReferenceTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func flowContext(t *testing.T, body map[string]any) (*gin.Context, *relaycommon.RelayInfo) {
	raw, err := common.Marshal(body)
	require.NoError(t, err)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	return c, &relaycommon.RelayInfo{OriginModelName: "omni-1.2-flash", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "omni-1.2-flash"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_public"}}
}

func TestFlowVNCStudioReferenceMatrix(t *testing.T) {
	service.InitHttpClient()
	client := service.GetHttpClient()
	old := client.Transport
	t.Cleanup(func() { client.Transport = old })
	a := &TaskAdaptor{videoStyle: "flow-vnc", baseURL: flowOrigin, apiKey: "test-only"}
	urls, ids := []string{}, []string{}
	var images [][]byte
	for i, host := range []string{"studio.open-codex.com", "pixgenhub.com", "studio1.open-codex.com"} {
		urls = append(urls, fmt.Sprintf("https://%s/api/public-reference/im%d?variant=original&expires=%d&signature=%064x", host, i, time.Now().Add(time.Hour).UnixMilli(), i))
		ids = append(ids, fmt.Sprintf("ref_%032x", i))
		im := image.NewRGBA(image.Rect(0, 0, 16, 16))
		im.Set(0, 0, color.RGBA{R: uint8(i), A: 255})
		var b bytes.Buffer
		require.NoError(t, png.Encode(&b, im))
		images = append(images, b.Bytes())
	}
	var gets, uploads int
	var fault string
	client.Transport = flowReferenceTransport(func(r *http.Request) (*http.Response, error) {
		resp := &http.Response{StatusCode: 200, Header: make(http.Header)}
		if r.Method == http.MethodGet {
			require.Empty(t, r.Header.Get("Authorization"))
			require.Equal(t, urls[gets], r.URL.String())
			resp.Header.Set("Content-Type", "image/png")
			resp.Body = io.NopCloser(bytes.NewReader(images[gets]))
			gets++
			if gets == 2 {
				switch fault {
				case "download":
					resp.StatusCode = 404
				case "redirect":
					resp.StatusCode = 302
					resp.Header.Set("Location", "https://example.org/")
				case "size":
					resp.ContentLength = maxStudioReferenceBytes + 1
				case "mime":
					resp.Header.Set("Content-Type", "image/jpeg")
				case "invalid":
					resp.Body = io.NopCloser(strings.NewReader("not image bytes"))
				case "network":
					return nil, fmt.Errorf("interrupted")
				}
			}
			return resp, nil
		}
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, flowOrigin+"/v1/videos/references", r.URL.String())
		require.Equal(t, "Bearer test-only", r.Header.Get("Authorization"))
		require.Equal(t, "image/png", r.Header.Get("Content-Type"))
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Equal(t, images[uploads], raw)
		receipt := map[string]any{"id": ids[uploads], "object": "video.reference", "mime_type": "image/png", "bytes": len(raw), "width": 16, "height": 16, "sha256": fmt.Sprintf("%x", sha256.Sum256(raw))}
		uploads++
		resp.StatusCode = 201
		if uploads == 2 {
			switch fault {
			case "upload":
				resp.StatusCode = 502
			case "bad-id":
				receipt["id"] = "unexpected"
			case "mismatch":
				receipt["sha256"] = strings.Repeat("0", 64)
			case "bytes":
				receipt["bytes"] = 0
			}
		}
		data, err := common.Marshal(receipt)
		require.NoError(t, err)
		resp.Body = io.NopCloser(bytes.NewReader(data))
		return resp, nil
	})
	body := map[string]any{"model": "omni-1.2-flash", "prompt": "test", "resolution": "1080p"}
	count := 0
	for _, aspect := range []string{"16:9", "9:16"} {
		body["aspect_ratio"] = aspect
		for seconds := 3; seconds <= 15; seconds++ {
			body["duration"] = seconds
			for n := 0; n <= 3; n++ {
				gets, uploads = 0, 0
				delete(body, "images")
				if n > 0 {
					body["images"] = urls[:n]
				}
				// First hop maps the Studio public ID without changing image order.
				body["model"] = "google/gemini-omni-1.2-flash"
				c, info := flowContext(t, body)
				first := &TaskAdaptor{}
				require.Nil(t, first.ValidateRequestAndSetAction(c, info))
				hop, err := first.BuildRequestBody(c, info)
				require.NoError(t, err)
				data, err := io.ReadAll(hop)
				require.NoError(t, err)
				var second map[string]any
				require.NoError(t, common.Unmarshal(data, &second))
				c, info = flowContext(t, second)
				require.Nil(t, a.ValidateRequestAndSetAction(c, info))
				result, err := a.BuildRequestBody(c, info)
				require.NoError(t, err)
				data, err = io.ReadAll(result)
				require.NoError(t, err)
				require.NotContains(t, string(data), "signature")
				require.Equal(t, n, gets)
				require.Equal(t, n, uploads)
				mode := "text"
				if n != 0 {
					mode = "references"
				}
				want, err := common.Marshal(map[string]any{"model": "omni-1.2-flash", "prompt": "test", "resolution": "1080p", "aspect_ratio": aspect, "reference_images": ids[:n], "seconds": seconds, "mode": mode})
				require.NoError(t, err)
				require.JSONEq(t, string(want), string(data))
				count++
			}
		}
	}
	require.Equal(t, 104, count)
	body["model"] = "omni-1.2-flash"
	for _, fault = range []string{"download", "redirect", "size", "mime", "invalid", "network", "upload", "bad-id", "mismatch", "bytes"} {
		gets, uploads = 0, 0
		c, info := flowContext(t, body)
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		reader, err := a.BuildRequestBody(c, info)
		require.ErrorIs(t, err, taskcommon.ErrReferencePreparation, fault)
		require.NotContains(t, err.Error(), "signature")
		require.Nil(t, reader)
		require.Equal(t, 2, gets)
		require.False(t, c.GetBool("grsai_video_submitted"))
	}
	for _, bad := range []any{nil, urls[0], []string{}, append(urls, urls[0]), []string{"https://example.com/img"}, []string{urls[0] + "&k=1"}, []string{strings.Replace(urls[0], "studio.", "other.", 1)}, []string{strings.Replace(urls[0], "expires=", "expires=0", 1)}, []string{strings.Replace(urls[0], "https:", "http:", 1)}} {
		body["images"] = bad
		c, info := flowContext(t, body)
		require.NotNil(t, a.ValidateRequestAndSetAction(c, info))
	}
	body["duration"], body["aspect_ratio"], body["images"], body["model"] = 10, "16:9", urls, "omni-1.1-flash"
	c, info := flowContext(t, body)
	require.NotNil(t, a.ValidateRequestAndSetAction(c, info))
	body["model"], body["prompt"] = "omni-1.2-flash", strings.Repeat("图", 5001)
	c, info = flowContext(t, body)
	require.NotNil(t, a.ValidateRequestAndSetAction(c, info))
}
