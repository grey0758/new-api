package service

import (
	"bytes"
	"context"
	"github.com/stretchr/testify/require"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type videoTransport func(*http.Request) (*http.Response, error)

func (f videoTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGrsaiVideoStorageAndExpiry(t *testing.T) {
	t.Setenv("GRSAI_VIDEO_R2_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "config"))
	require.NoError(t, os.WriteFile(os.Getenv("GRSAI_VIDEO_R2_CREDENTIALS_FILE"), []byte(`{"account":"00000000000000000000000000000000","bucket":"videosgp-3016-video-cache","accessKeyID":"fixture","secretAccessKey":"fixture","sessionToken":"fixture"}`), 0600))
	media := []byte("\x00\x00\x00\x18ftypisomfixture")
	var stored []byte
	var expires string
	var uploads, downloads int
	old := videoR2Client
	t.Cleanup(func() { videoR2Client = old })
	videoR2Client = &http.Client{Transport: videoTransport(func(req *http.Request) (*http.Response, error) {
		r := &http.Response{StatusCode: 200, Body: http.NoBody, Header: make(http.Header)}
		if req.URL.Host == "file1.aitohumanize.com" {
			downloads++
			require.Empty(t, req.Header.Get("Authorization"))
			r.Body = io.NopCloser(bytes.NewReader(media))
			r.ContentLength = int64(len(media))
			return r, nil
		}
		require.Contains(t, req.Header.Get("Authorization"), "AWS4-HMAC-SHA256")
		switch req.Method {
		case "HEAD":
			if len(stored) == 0 {
				r.StatusCode = 404
			}
		case "PUT":
			uploads++
			require.Equal(t, "*", req.Header.Get("If-None-Match"))
			expires = req.Header.Get("X-Amz-Meta-Expires")
			var e error
			stored, e = io.ReadAll(req.Body)
			require.NoError(t, e)
		case "GET":
			r.Header.Set("X-Amz-Meta-Expires", expires)
			r.Body = io.NopCloser(bytes.NewReader(stored))
		}
		return r, nil
	})}
	for i := 0; i < 2; i++ {
		require.NoError(t, StoreGrsaiVideo(context.Background(), "test-id", "https://file1.aitohumanize.com/sample.mp4"))
	}
	require.Equal(t, 1, uploads)
	require.Equal(t, 1, downloads)
	r, e := ReadGrsaiVideo(context.Background(), "test-id", "")
	require.NoError(t, e)
	b, e := io.ReadAll(r.Body)
	r.Body.Close()
	require.NoError(t, e)
	require.Equal(t, media, b)
	require.True(t, strings.HasPrefix(r.Header.Get("Cache-Control"), "private, max-age="))
	expires = strconv.FormatInt(time.Now().Add(-time.Second).Unix(), 10)
	r, e = ReadGrsaiVideo(context.Background(), "test-id", "")
	require.NoError(t, e)
	require.Equal(t, 410, r.StatusCode)
	require.Equal(t, http.NoBody, r.Body)
}

// Accept a separately supplied MP4 to verify the real scoped R2 credentials
// and production signing path. Ordinary package tests run entirely offline.
func TestLiveGrsai3016R2(t *testing.T) {
	source := os.Getenv("GRSAI_VIDEO_TEST_MP4")
	if source == "" {
		t.Skip("requires the operator's R2 fixture")
	}
	media, err := os.ReadFile(source)
	require.NoError(t, err)
	id := strconv.FormatInt(time.Now().UnixNano(), 10)
	live := videoR2Client
	videoR2Client = &http.Client{Transport: videoTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "r2-fixture.grsai.com" {
			return &http.Response{StatusCode: 200, ContentLength: int64(len(media)), Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(media))}, nil
		}
		return http.DefaultTransport.RoundTrip(req)
	}), Timeout: time.Minute}
	defer func() { videoR2Client = live }()
	require.NoError(t, StoreGrsaiVideo(context.Background(), id, "https://r2-fixture.grsai.com/clip.mp4"))
	for _, rg := range []string{"", "bytes=0-31"} {
		r, e := ReadGrsaiVideo(context.Background(), id, rg)
		require.NoError(t, e)
		data, e := io.ReadAll(r.Body)
		r.Body.Close()
		require.NoError(t, e)
		if rg == "" {
			require.Equal(t, 200, r.StatusCode)
			require.Equal(t, media, data)
		} else {
			require.Equal(t, 206, r.StatusCode)
			require.Equal(t, media[:32], data)
		}
		require.Contains(t, r.Header.Get("Cache-Control"), "private, max-age=")
	}
}
