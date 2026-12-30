package sora

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	"github.com/stretchr/testify/require"
)

func TestOmniReferenceRecovery(t *testing.T) {
	a := TaskAdaptor{baseURL: flowOrigin, apiKey: "fixture"}
	var urls, ids []string
	var data [][]byte
	for i := 0; i < 3; i++ {
		urls = append(urls, fmt.Sprintf("https://studio.open-codex.com/api/public-reference/%d?variant=original&expires=%d&signature=%064x", i, time.Now().Add(time.Hour).UnixMilli(), i))
		ids = append(ids, fmt.Sprintf("ref_%032x", i))
		var buf bytes.Buffer
		require.NoError(t, png.Encode(&buf, image.NewGray(image.Rect(0, 0, 64+i, 64))))
		data = append(data, buf.Bytes())
	}
	for _, tc := range []struct {
		kind          string
		ok            bool
		reads, writes int
	}{
		{"timeout", true, 3, 4}, {"gateway", true, 3, 4}, {"reset", true, 3, 4}, {"download_truncated", true, 4, 3},
		{"mislabeled", true, 3, 3}, {"binary", true, 3, 3}, {"timeout_twice", false, 2, 3},
		{"invalid_receipt", false, 2, 2}, {"permanent", false, 2, 2}, {"cancel", false, 2, 2},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reads, writes, index := 0, 0, 0
			rt := flowReferenceTransport(func(r *http.Request) (*http.Response, error) {
				res := &http.Response{StatusCode: 200, Header: make(http.Header), Body: http.NoBody}
				require.Less(t, index, len(data))
				if r.Method == "GET" {
					reads++
					require.Empty(t, r.Header.Get("Authorization"))
					require.Equal(t, urls[index], r.URL.String())
					res.Header.Set("Content-Type", "image/png")
					res.Body = io.NopCloser(bytes.NewReader(data[index]))
					res.ContentLength = int64(len(data[index]))
					if reads == 2 {
						switch tc.kind {
						case "mislabeled":
							res.Header.Set("Content-Type", "image/jpeg")
						case "binary":
							res.Header.Set("Content-Type", "application/octet-stream")
						case "download_truncated":
							res.ContentLength++
						}
					}
					return res, nil
				}
				require.Equal(t, "POST", r.Method)
				require.Equal(t, flowOrigin+"/v1/videos/references", r.URL.String())
				require.Equal(t, "image/png", r.Header.Get("Content-Type"))
				deadline, ok := r.Context().Deadline()
				require.True(t, ok)
				require.Greater(t, time.Until(deadline), 30*time.Second)
				b, e := io.ReadAll(r.Body)
				require.NoError(t, e)
				require.Equal(t, data[index], b)
				writes++
				if index == 1 && (writes == 2 || tc.kind == "timeout_twice") {
					switch tc.kind {
					case "timeout", "timeout_twice":
						return nil, context.DeadlineExceeded
					case "cancel":
						cancel()
						return nil, context.DeadlineExceeded
					case "reset":
						return nil, syscall.ECONNRESET
					case "gateway":
						res.StatusCode = 502
						return res, nil
					case "permanent":
						res.StatusCode = 400
						return res, nil
					case "invalid_receipt":
						res.StatusCode = 201
						res.Body = io.NopCloser(strings.NewReader("{}"))
						return res, nil
					}
				}
				reply, err := common.Marshal(map[string]any{"id": ids[index], "object": "video.reference", "width": 64 + index, "height": 64, "bytes": len(b), "mime_type": "image/png", "sha256": fmt.Sprintf("%x", sha256.Sum256(b))})
				require.NoError(t, err)
				res.StatusCode = 201
				res.Body = io.NopCloser(bytes.NewReader(reply))
				index++
				return res, nil
			})
			got, err := a.prepareFlowReferences(ctx, rt, urls)
			if tc.ok {
				require.NoError(t, err)
				require.Equal(t, ids, got)
			} else {
				require.ErrorIs(t, err, taskcommon.ErrReferencePreparation)
				require.Nil(t, got)
			}
			require.Equal(t, tc.reads, reads)
			require.Equal(t, tc.writes, writes)
		})
	}
}

func TestOmniReferenceSize(t *testing.T) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	require.NoError(t, enc.Encode(&buf, image.NewGray(image.Rect(0, 0, 3000, 2100))))
	require.Greater(t, buf.Len(), 5<<20)
	require.Less(t, buf.Len(), maxStudioReferenceBytes)
	for _, limit := range []bool{false, true} {
		client := &http.Client{Transport: flowReferenceTransport(func(*http.Request) (*http.Response, error) {
			body := io.Reader(bytes.NewReader(buf.Bytes()))
			if limit {
				body = io.MultiReader(body, bytes.NewReader(make([]byte, maxStudioReferenceBytes-buf.Len()+1)))
			}
			return &http.Response{StatusCode: 200, ContentLength: -1, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(body)}, nil
		})}
		img, fault := readReference(context.Background(), client, "https://studio.open-codex.com/")
		if limit {
			require.Equal(t, "size", fault.reason)
		} else {
			require.Nil(t, fault)
			require.Equal(t, buf.Bytes(), img.data)
		}
	}
}
